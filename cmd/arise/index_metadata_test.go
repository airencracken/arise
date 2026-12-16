package main

import (
	"context"
	"crypto/md5"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/resolversnapshot"
)

func TestIndexMetadataHelper(t *testing.T) {
	root := os.Getenv("ARISE_TEST_METADATA_ROOT")
	if root == "" {
		return
	}
	*portageConfigRoot = filepath.Join(root, "etc", "portage")
	runIndex(filepath.Join(root, "db"), filepath.Join(root, "gentoo"))
}

func TestIndexEvaluatesUncachedOverlayAndPreservesPreviousOnFailure(t *testing.T) {
	if _, err := exec.LookPath("sandbox"); err != nil {
		t.Skip("Portage sandbox is unavailable")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "vdb"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("gentoo/profiles/repo_name", "gentoo\n")
	write("overlay/profiles/repo_name", "comfyware\n")
	write("overlay/metadata/layout.conf", "masters = gentoo\n")
	write("etc/portage/repos.conf/test.conf", fmt.Sprintf("[gentoo]\nlocation = %s/gentoo\n[comfyware]\nlocation = %s/overlay\n", root, root))
	for _, name := range []string{"first", "second"} {
		const body = "EAPI=8\nSLOT=0\nKEYWORDS=amd64\n"
		write("gentoo/dev-libs/"+name+"/"+name+"-1.ebuild", body)
		write("gentoo/metadata/md5-cache/dev-libs/"+name+"-1", body+fmt.Sprintf("_md5_=%x\n", md5.Sum([]byte(body))))
	}
	eclass := "gentoo/eclass/dependencies.eclass"
	const initial = "SLOT=0\nKEYWORDS=amd64\nRDEPEND=dev-libs/first\n"
	write(eclass, initial)
	write("overlay/acct-group/imvault/imvault-0.ebuild", "EAPI=8\nSLOT=0\nKEYWORDS=amd64\n")
	write("overlay/acct-user/imvault/imvault-0.ebuild", "EAPI=8\nSLOT=0\nKEYWORDS=amd64\nRDEPEND=acct-group/imvault\n")
	const source = `EAPI=8
inherit dependencies
RDEPEND="acct-user/imvault"
DESCRIPTION="an uncached overlay package"
src_install() { die "index must not execute src_install"; }
`
	write("overlay/www-apps/imvault/imvault-1.ebuild", source)
	refresh := func() (string, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIndexMetadataHelper$")
		cmd.Env = append(os.Environ(), "ARISE_TEST_METADATA_ROOT="+root)
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	assertPlan := func(dependency string) {
		t.Helper()
		db, err := ingest.OpenReadOnlyDB(filepath.Join(root, "db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		g, err := graph.BuildFromState(db, filepath.Join(root, "vdb"), 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{"imvault", "www-apps/imvault"} {
			result, err := resolve.Resolve(g.ToResolveGraph(), []string{target}, resolve.DefaultResolveConfig())
			if err != nil {
				t.Fatalf("resolve %s: %v", target, err)
			}
			var packages []string
			for _, action := range result.Install {
				packages = append(packages, action.Atom.CP())
			}
			slices.Sort(packages)
			if want := []string{"acct-group/imvault", "acct-user/imvault", dependency, "www-apps/imvault"}; !slices.Equal(packages, want) || !result.Verified {
				t.Fatalf("plan for %s = %v (verified %v), want %v", target, packages, result.Verified, want)
			}
		}
	}
	if output, err := refresh(); err != nil {
		t.Fatalf("index uncached overlay: %v\n%s", err, output)
	}
	assertPlan("dev-libs/first")
	// Install a previously correct cache before changing a master eclass.
	write("overlay/metadata/md5-cache/www-apps/imvault-1", fmt.Sprintf("EAPI=8\nSLOT=0\nKEYWORDS=amd64\nRDEPEND=acct-user/imvault dev-libs/first\n_eclasses_=dependencies\t%x\n_md5_=%x\n", md5.Sum([]byte(initial)), md5.Sum([]byte(source))))
	// A changed inherited eclass must be evaluated again, even when the ebuild
	// itself and the previous database generation are unchanged.
	write(eclass, "SLOT=0\nKEYWORDS=amd64\nRDEPEND=dev-libs/second\n")
	if output, err := refresh(); err != nil {
		t.Fatalf("refresh changed eclass: %v\n%s", err, output)
	}
	assertPlan("dev-libs/second")
	active, err := os.Readlink(filepath.Join(root, "db"))
	if err != nil {
		t.Fatal(err)
	}
	write(eclass, "die 'metadata exploded'\n")
	output, err := refresh()
	if err == nil || !strings.Contains(output, "metadata exploded") || !strings.Contains(output, "previous index preserved") {
		t.Fatalf("failed refresh = %v\n%s", err, output)
	}
	if after, err := os.Readlink(filepath.Join(root, "db")); err != nil || after != active {
		t.Fatalf("failed refresh replaced active snapshot: %q -> %q (%v)", active, after, err)
	}
	assertPlan("dev-libs/second")
}

// PMS 3.1. Keep names beyond both the default scanner buffer and Badger's
// key limit intact from a real md5-cache through a second index generation.
func TestPMSIndexSnapshotNames(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			slot := strings.Repeat("s", 1<<16) + "0"
			flag := strings.Repeat("f", 1<<16) + "1"
			body := "EAPI=" + api + "\nDESCRIPTION=long\nSLOT=" + slot + "\nIUSE=" + flag + "\nKEYWORDS=amd64\n"
			for name, data := range map[string]string{
				"etc/portage/repos.conf":                    "[gentoo]\nlocation = " + root + "/gentoo\n",
				"gentoo/profiles/repo_name":                 "gentoo\n",
				"gentoo/dev-libs/long/long-1.ebuild":        body,
				"gentoo/metadata/md5-cache/dev-libs/long-1": body + fmt.Sprintf("_md5_=%x\n", md5.Sum([]byte(body))),
			} {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for _, want := range []string{"1 changed, 0 unchanged", "0 changed, 1 unchanged"} {
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestIndexMetadataHelper$")
				cmd.Env = append(os.Environ(), "ARISE_TEST_METADATA_ROOT="+root)
				if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), want) {
					t.Fatalf("index wanted %q: %v (%.360s)", want, err, out)
				}
				got, err := resolversnapshot.Read(filepath.Join(root, "db"))
				if err != nil || len(got) != 1 || got[0].SLOT != slot || got[0].IUSE != flag || got[0].EAPI != api {
					t.Fatalf("snapshot did not retain declarations, got %d records: %v", len(got), err)
				}
			}
		})
	}
}

// Exercise the actual atomic index publication path. Keep an apparently
// usable cache while swapping headers under both a master and its overlay.
func TestPMSIndexBoundary(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, body string) {
				t.Helper()
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("etc/portage/repos.conf/test.conf", fmt.Sprintf("[gentoo]\nlocation = %s/gentoo\n[overlay]\nlocation = %s/overlay\n", root, root))
			write("overlay/metadata/layout.conf", "masters = gentoo\n")
			type fixture struct{ repo, pn string }
			trees := []fixture{{"gentoo", "base"}, {"overlay", "child"}}
			recipe := func(f fixture, v, level, extra string) string {
				source := "EAPI=" + level + "\nSLOT=0\nDESCRIPTION=source\n" + extra
				write(f.repo+"/cat/"+f.pn+"/"+f.pn+"-"+v+".ebuild", source)
				return source
			}
			for _, f := range trees {
				write(f.repo+"/profiles/repo_name", f.repo+"\n")
				write(f.repo+"/profiles/eapi", api+"\n")
				write(f.repo+"/profiles/categories", "cat\n")
				body := recipe(f, "1", api, "")
				write(f.repo+"/metadata/md5-cache/cat/"+f.pn+"-1", fmt.Sprintf("EAPI=%s\nSLOT=0\nDESCRIPTION=cached\n_md5_=%x\n", api, md5.Sum([]byte(body))))
				body = recipe(f, "2", "0"+api, ": > '"+root+"/unexpected'\n")
				// Even a matching checksum must not authorize an unknown header.
				write(f.repo+"/metadata/md5-cache/cat/"+f.pn+"-2", fmt.Sprintf("EAPI=%s\nSLOT=0\nDESCRIPTION=poison\n_md5_=%x\n", api, md5.Sum([]byte(body))))
				recipe(f, "3", api, ": > '"+root+"/"+f.pn+"-control'\n")
			}
			refresh := func(failure bool) string {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIndexMetadataHelper$")
				cmd.Env = append(os.Environ(), "ARISE_TEST_METADATA_ROOT="+root)
				output, err := cmd.CombinedOutput()
				if (err != nil) != failure || ctx.Err() != nil {
					t.Fatalf("refresh: %v\n%s", err, output)
				}
				if _, err := os.Stat(filepath.Join(root, "unexpected")); !os.IsNotExist(err) {
					t.Fatalf("unknown version was sourced: %v", err)
				}
				return string(output)
			}
			check := func(want map[string]string) {
				t.Helper()
				db, err := ingest.OpenReadOnlyDB(filepath.Join(root, "db"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				for _, f := range trees {
					if _, err := os.Stat(filepath.Join(root, f.pn+"-control")); err != nil {
						t.Fatal("positive control never sourced", err)
					}
					versions, err := ingest.QueryVersions(db, "cat/"+f.pn)
					if err != nil || len(versions) != len(want) {
						t.Fatalf("%s returned %d versions, want %v: %v", f.pn, len(versions), want, err)
					}
					for _, v := range versions {
						if v.EAPI != api || want[v.Version] != v.DESCRIPTION || v.DESCRIPTION == "" || v.Repository != f.repo {
							t.Fatalf("unexpected version %+v", v)
						}
					}
				}
			}
			refresh(false)
			check(map[string]string{"1": "cached", "3": "source"})
			for _, f := range trees {
				recipe(f, "1", "future", ": > '"+root+"/unexpected'\n")
				recipe(f, "2", api, "")
				recipe(f, "3", api, "EAPI=invalid\n")
				recipe(f, "4", api, "")
				recipe(f, "5", api, "SLOT=bad/slot/name\n")
				recipe(f, "6", api, "RDEPEND='${DEPEND}'\n")
			}
			output := refresh(false)
			if !strings.Contains(output, "EAPI") || !strings.Contains(output, "child-3") || !strings.Contains(output, "base-5") || !strings.Contains(output, "child-6") {
				t.Fatalf("missing rejection diagnostic: %s", output)
			}
			want := map[string]string{"2": "source", "4": "source"}
			check(want)
			write("gentoo/profiles/eapi", "future\n")
			if out := refresh(true); !strings.Contains(out, "previous index preserved") {
				t.Fatal(out)
			}
			check(want)
		})
	}
}
