package clean

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/worklease"
	"golang.org/x/sys/unix"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) Options {
	t.Helper()
	dir := t.TempDir()
	o := Options{Target: "distfiles", Root: dir, Distdir: dir + "/dist", Pkgdir: dir + "/pkgs", Workdir: dir + "/work", VDB: dir + "/vdb", Resume: dir + "/work/resume", Journal: dir + "/journal", Repositories: []string{dir + "/repo"}}
	for _, p := range []string{o.VDB, o.Distdir, o.Pkgdir, o.Workdir} {
		if err := os.Mkdir(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	addPackage(t, o.Repositories[0], "foo", "foo.tar.gz", "")
	return o
}

func addPackage(t *testing.T, repo, pkg, name, restrict string) {
	t.Helper()
	base := "app-test/" + pkg
	src := "EAPI=8\nSLOT=0\nSRC_URI=https://example.org/" + name + "\nRESTRICT=" + restrict + "\n"
	put(t, repo+"/"+base+"/"+pkg+"-1.ebuild", src)
	put(t, repo+"/"+base+"/Manifest", "DIST "+name+" 1 SHA512 "+strings.Repeat("a", 128)+"\n")
	put(t, repo+"/metadata/md5-cache/"+base+"-1", src+"_md5_="+metadata.SourceDigest([]byte(src))+"\n")
}

func pkg(t *testing.T, o Options, pf string) string {
	t.Helper()
	p := "app-test/foo/" + pf + "-1.gpkg.tar"
	image := t.TempDir()
	put(t, image+"/payload", "data")
	if err := os.MkdirAll(filepath.Dir(o.Pkgdir+"/"+p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := binpkg.CreateGPKG(context.Background(), binpkg.GPKGCreateRequest{Path: o.Pkgdir + "/" + p, Basename: pf, ImageRoot: image, Metadata: map[string][]byte{"CATEGORY": []byte("app-test\n"), "PF": []byte(pf + "\n"), "SLOT": []byte("0\n"), "EAPI": []byte("8\n")}}); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPackageIndexes(t *testing.T) {
	for ext, tool := range map[string]string{"gz": "gzip", "xz": "xz", "bz2": "bzip2", "zst": "zstd", "lz4": "lz4", "lz": "lzip", "lzo": "lzop"} {
		t.Run(ext, func(t *testing.T) {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skip(tool)
			}
			o := fixture(t)
			o.Target = "binpkgs"
			o.Apply = true
			keep, old := pkg(t, o, "foo-1"), pkg(t, o, "foo-2")
			raw := fmt.Sprintf("PACKAGES: 2\n\nCPV: app-test/foo-1\nEXTRA: hello\nPATH: %s\n\nCPV: app-test/foo-2\nPATH: %s\n\n", keep, old)
			put(t, o.Pkgdir+"/Packages", raw)
			cmd := exec.CommandContext(t.Context(), tool, "-c")
			cmd.Stdin = strings.NewReader(raw)
			blob, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			path := o.Pkgdir + "/Packages." + ext
			put(t, path, string(blob))
			report, err := Run(t.Context(), o, time.Now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Sections[0].Items) != 1 {
				t.Fatalf("%+v", report)
			}
			if _, err := os.Stat(o.Pkgdir + "/" + old); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			plain, err := os.ReadFile(o.Pkgdir + "/Packages")
			if err != nil || !bytes.Contains(plain, []byte("EXTRA: hello")) || bytes.Contains(plain, []byte(old)) {
				t.Fatalf("Packages %s %v", plain, err)
			}
			result, err := exec.CommandContext(t.Context(), tool, "-dc", path).Output()
			if err != nil || !bytes.Equal(result, plain) {
				t.Fatalf("compressed index differs: %v", err)
			}
		})
	}
}

func install(t *testing.T, o Options, cpv string) {
	t.Helper()
	for file, data := range map[string]string{"SLOT": "0", "EAPI": "8", "repository": "gentoo", "CONTENTS": "", "CATEGORY": filepath.Dir(cpv), "PF": filepath.Base(cpv)} {
		put(t, filepath.Join(o.VDB, cpv, file), data)
	}
}

func TestUnavailableInstalledSources(t *testing.T) {
	o := fixture(t)
	install(t, o, "app-test/gone-1")
	put(t, o.Distdir+"/gone.tar.xz", "offline")
	put(t, o.Distdir+"/other.tar.xz", "offline")
	put(t, o.Distdir+"/unused.tar.xz", "unused")
	put(t, o.VDB+"/app-test/gone-1/SRC_URI", "x? ( https://example.org/a -> other.tar.xz )")
	cmd := exec.CommandContext(t.Context(), "bzip2", "-c")
	cmd.Stdin = strings.NewReader("declare -x A=\"gone.tar.xz\"\ntouch " + o.Root + "/executed\n")
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	put(t, o.VDB+"/app-test/gone-1/environment.bz2", string(data))
	o.Apply = true
	result, err := Run(t.Context(), o, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Sections[0].Items) != 1 || filepath.Base(result.Sections[0].Items[0].Path) != "unused.tar.xz" {
		t.Fatalf("%+v", result)
	}
	if _, err := os.Stat(o.Root + "/executed"); !os.IsNotExist(err) {
		t.Fatal("executed saved environment")
	}
}

func TestDistfileProtectionAcrossTrees(t *testing.T) {
	o := fixture(t)
	second := o.Root + "/overlay"
	o.Repositories = append(o.Repositories, second)
	addPackage(t, second, "also", "foo.tar.gz", "fetch")
	addPackage(t, second, "unused", "fetchable.tar.xz", "")
	addPackage(t, second, "stale", "unknown.tar.gz", "")
	put(t, second+"/app-test/stale/stale-1.ebuild", "RESTRICT=fetch")
	for _, name := range []string{"foo.tar.gz", "fetchable.tar.xz", "unknown.tar.gz", "outside.tar.gz", "orphan.tar.gz", "hard.tar.gz", "recent.tar.gz", "notes", ".hidden.zip", "x.tar.gz.partial"} {
		put(t, o.Distdir+"/"+name, "data")
	}
	if err := os.Link(o.Distdir+"/hard.tar.gz", o.Root+"/second"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(o.Distdir+"/outside.tar.gz", o.Distdir+"/link.tar.gz"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(48 * time.Hour)
	o.Age = 24 * time.Hour
	for _, name := range []string{"recent.tar.gz", "outside.tar.gz"} {
		if err := os.Chtimes(o.Distdir+"/"+name, now, now); err != nil {
			t.Fatal(err)
		}
	}
	check := func(expected string) {
		t.Helper()
		r, err := Run(t.Context(), o, now)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, item := range r.Sections[0].Items {
			names = append(names, filepath.Base(item.Path))
		}
		if got := strings.Join(names, " "); got != expected {
			t.Fatalf("got %q want %q", got, expected)
		}
	}
	check("orphan.tar.gz")
	o.Deep = true
	check("fetchable.tar.xz orphan.tar.gz")
	o.Apply = true
	check("fetchable.tar.xz orphan.tar.gz")
	check("")
}

func TestProtectionOnIncompleteEvidence(t *testing.T) {
	for _, cause := range []string{"resume", "concurrent", "portage", "broken backup", "corrupt index", "signed", "interrupted", "broken manifest", "active journal", "missing repo", "corrupt environment", "active fetch"} {
		t.Run(cause, func(t *testing.T) {
			o := fixture(t)
			o.Apply = true
			o.Target = "all"
			file := o.Distdir + "/gone.tar.gz"
			put(t, file, "data")
			switch cause {
			case "resume":
				put(t, o.Resume, "{}")
			case "concurrent":
				put(t, o.Resume+".concurrent-1", "{}")
			case "portage":
				put(t, o.Root+"/var/cache/edb/mtimedb", `{"resume":{"mergelist":[["ebuild","/","app-test/foo-1","merge"]]}}`)
			case "broken backup":
				put(t, o.Root+"/var/cache/edb/mtimedb", `{"resume_backup":{}}`)
			case "corrupt index":
				put(t, o.Pkgdir+"/Packages.gz", "bad")
			case "signed":
				put(t, o.Pkgdir+"/Packages.asc", "signature")
			case "interrupted":
				put(t, o.VDB+"/app-test/bad-1/EAPI", "8")
			case "broken manifest":
				put(t, o.Repositories[0]+"/app-test/foo/Manifest", "DIST gone.tar.gz invalid")
			case "active journal":
				if _, err := journal.Begin(o.Journal, o.Root); err != nil {
					t.Fatal(err)
				}
			case "missing repo":
				o.Repositories = append(o.Repositories, o.Root+"/missing")
			case "corrupt environment":
				install(t, o, "app-test/gone-1")
				put(t, o.VDB+"/app-test/gone-1/environment.bz2", "bad")
			case "active fetch":
				f, err := os.Create(o.Distdir + "/.gone.tar.gz.arise.lock")
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Run(t.Context(), o, time.Now().Add(time.Hour)); err == nil {
				t.Fatal("expected refusal")
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "data" {
				t.Fatal("lost archive", err)
			}
		})
	}
}

func TestBinpkgVersionAndRecoveryProtection(t *testing.T) {
	o := fixture(t)
	o.Target = "binpkgs"
	o.Apply = true
	o.Keep = 1
	for _, name := range []string{"foo-1", "foo-2", "foo-3", "foo-9", "foo-10"} {
		pkg(t, o, name)
	}
	install(t, o, "app-test/foo-2")
	put(t, o.Root+"/var/cache/edb/mtimedb", `{"resume_backup":{"mergelist":[["binary","/","app-test/foo-3","merge"]]}}`)
	put(t, o.Pkgdir+"/.arise-recovery/objects/backup.gpkg.tar", "backup")
	put(t, o.Pkgdir+"/app-test/invalid.tbz2", "unknown")
	report, err := Run(t.Context(), o, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	items := report.Sections[0].Items
	if len(items) != 1 || filepath.Base(items[0].Path) != "foo-9-1.gpkg.tar" {
		t.Fatalf("items %v", items)
	}
	for _, name := range []string{".arise-recovery/objects/backup.gpkg.tar", "app-test/invalid.tbz2", "app-test/foo/foo-10-1.gpkg.tar"} {
		if _, err := os.Stat(o.Pkgdir + "/" + name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAllPartialPreviewBlocksApply(t *testing.T) {
	o := fixture(t)
	o.Target = "all"
	put(t, o.Distdir+"/unused.tar.gz", "keep")
	put(t, o.Pkgdir+"/Packages.unsupported", "do not invalidate")
	now := time.Now().Add(time.Hour)
	r, err := Run(t.Context(), o, now)
	if err != nil || len(r.Sections) != 4 || len(r.Sections[0].Items) != 1 || r.Sections[1].Error == "" || r.Bytes != r.Sections[0].Bytes {
		t.Fatalf("%+v %v", r, err)
	}
	o.Apply = true
	if _, err := Run(t.Context(), o, now); err == nil {
		t.Fatal("expected failure")
	}
	if _, err := os.Stat(o.Distdir + "/unused.tar.gz"); err != nil {
		t.Fatal(err)
	}
}

func TestDeepAllRetainsRestrictedBinpkg(t *testing.T) {
	o := fixture(t)
	o.Target = "all"
	o.Deep = true
	addPackage(t, o.Repositories[0], "foo", "foo.tar.gz", "fetch")
	pkg(t, o, "foo-1")
	r, err := Run(t.Context(), o, time.Now().Add(time.Hour))
	if err != nil || len(r.Sections[1].Items) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestChangedFileRejected(t *testing.T) {
	o := fixture(t)
	file := o.Distdir + "/old.tar.gz"
	put(t, file, "old")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	p := plan{kind: "distfiles"}
	p.add(file, "old", info)
	if err := os.Rename(file, file+".moved"); err != nil {
		t.Fatal(err)
	}
	put(t, file, "new")
	if err := p.remove(t.Context(), o, time.Now()); err == nil {
		t.Fatal("accepted replacement")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "new" {
		t.Fatal("lost replacement", err)
	}
}

func TestStorageAgeFloorAndLiveLease(t *testing.T) {
	o := fixture(t)
	o.Target = "builds"
	o.Apply = true
	dir := filepath.Join(o.Workdir, "staging-1000")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	lease, err := worklease.Track(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	put(t, dir+"/fixture", "contents")
	r, err := Run(t.Context(), o, time.Now().Add(72*time.Hour))
	if err != nil || r.Bytes != 0 {
		t.Fatalf("active build %+v, %v", r, err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}

func TestActivePackagePublisher(t *testing.T) {
	o := fixture(t)
	o.Target = "binpkgs"
	o.Apply = true
	p := pkg(t, o, "foo-2")
	f, err := os.Create(filepath.Join(o.Pkgdir, ".arise-packages.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), o, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("removed during publication")
	}
	if _, err := os.Stat(filepath.Join(o.Pkgdir, p)); err != nil {
		t.Fatal(err)
	}
}

func TestMissingManifestDoesNotDiscardKnownDownload(t *testing.T) {
	o := fixture(t)
	o.Apply = true
	put(t, o.Distdir+"/foo.tar.gz", "preserve")
	if err := os.Remove(o.Repositories[0] + "/app-test/foo/Manifest"); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), o, time.Now().Add(time.Hour)); err == nil {
		t.Fatal("missing Manifest ignored")
	}
	if _, err := os.Stat(o.Distdir + "/foo.tar.gz"); err != nil {
		t.Fatal(err)
	}
}

func TestInstalledArchivesAfterSameVersionRefresh(t *testing.T) {
	for _, deep := range []bool{false, true} {
		t.Run(fmt.Sprintf("deep=%t", deep), func(t *testing.T) {
			o := fixture(t)
			o.Deep = deep
			install(t, o, "app-test/foo-1")
			cmd := exec.CommandContext(t.Context(), "bzip2", "-c")
			cmd.Stdin = strings.NewReader("declare -x A=\"original.tar.gz\"\nAA='original.tar.gz optional.tar.xz'\n")
			data, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			put(t, o.VDB+"/app-test/foo-1/environment.bz2", string(data))
			for _, name := range []string{"original.tar.gz", "optional.tar.xz", "foo.tar.gz", "unused.zip"} {
				put(t, o.Distdir+"/"+name, "offline")
			}
			for _, apply := range []bool{false, true} {
				o.Apply = apply
				result, err := Run(t.Context(), o, time.Now().Add(time.Hour))
				if err != nil {
					t.Fatal(err)
				}
				if items := result.Sections[0].Items; len(items) != 1 || filepath.Base(items[0].Path) != "unused.zip" {
					t.Fatalf("apply=%t: %+v", apply, items)
				}
			}
			for _, name := range []string{"original.tar.gz", "optional.tar.xz", "foo.tar.gz"} {
				if _, err := os.Stat(o.Distdir + "/" + name); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestKeepVersionsPreservesDistinctRollbackBuilds(t *testing.T) {
	o := fixture(t)
	o.Target, o.Keep = "binpkgs", 2
	oldest := pkg(t, o, "foo-8")
	rollback := pkg(t, o, "foo-9")
	newest := pkg(t, o, "foo-10")
	data, err := os.ReadFile(filepath.Join(o.Pkgdir, newest))
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(o.Pkgdir, "app-test/foo/foo-10-2.gpkg.tar"), string(data))
	now := time.Now().Add(time.Hour)
	preview, err := Run(t.Context(), o, now)
	if err != nil || len(preview.Sections[0].Items) != 2 {
		t.Fatalf("archive count %+v: %v", preview, err)
	}
	o.KeepVersions = 2
	for _, apply := range []bool{false, true} {
		o.Apply = apply
		r, err := Run(t.Context(), o, now)
		if err != nil || len(r.Sections[0].Items) != 1 || r.Sections[0].Items[0].Path != filepath.Join(o.Pkgdir, oldest) {
			t.Fatalf("apply %v: %+v %v", apply, r, err)
		}
	}
	for _, kept := range []string{rollback, newest, "app-test/foo/foo-10-2.gpkg.tar"} {
		if _, err := os.Stat(filepath.Join(o.Pkgdir, kept)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(o.Pkgdir, oldest)); !os.IsNotExist(err) {
		t.Fatalf("old copy survived: %v", err)
	}
}
