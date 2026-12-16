package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func TestExecuteRealSourceAndBinaryUpgradeIntoDisposableRoot(t *testing.T) {
	for _, lane := range []string{"source", "binary"} {
		for _, jobs := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/jobs=%d", lane, jobs), func(t *testing.T) {
				if lane == "source" {
					if _, err := exec.LookPath("sandbox"); err != nil {
						t.Skip("Portage sandbox is unavailable")
					}
				}
				base := t.TempDir()
				repo, root := filepath.Join(base, "repo"), filepath.Join(base, "root")
				for _, dir := range []string{filepath.Join(repo, "eclass"), filepath.Join(repo, "app-misc/demo"), root} {
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
				}
				cfg := Config{Jobs: jobs, ResumePath: filepath.Join(base, "resume"), Rebuild: rebuild.RebuildConfig{
					RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work"),
					PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
					PhaseProtocol: true, Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
				}}
				active := cfg.ResumePath
				cfg.OnResumePath = func(path string) { active = path }
				finalized := 0
				cfg.OnActionStage = func(_, _ int, _ resolve.PkgAction, stage string) {
					if stage != "finalize" {
						return
					}
					finalized++
					if tasks, err := resolve.LoadResume(active); !errors.Is(err, resolve.ErrResumeFinalizing) || len(tasks) != 0 {
						t.Errorf("checkpoint at %s finalize: %v, %v", lane, tasks, err)
					}
				}
				for step, version := range []string{"1", "2", "2"} {
					selected := action(t, "app-misc/demo-"+version)
					selected.Slot, selected.RepositoryPath, selected.MergeType = "0", repo, lane
					if step == 1 {
						selected.Action, selected.InstalledVersion = "update", "1"
					} else if step == 2 {
						selected.Action, selected.InstalledVersion = "reinstall", "2"
					}
					if lane == "source" {
						body := fmt.Sprintf("EAPI=8\nSLOT=0\nS=\"${WORKDIR}/${P}\"\nsrc_unpack() { mkdir -p \"${S}\"; }\nsrc_install() { insinto /usr/share/demo; echo %s > \"${T}/current\"; doins \"${T}/current\"; newins \"${T}/current\" version-%s; }\n", version, version)
						if err := os.WriteFile(filepath.Join(repo, "app-misc/demo/demo-"+version+".ebuild"), []byte(body), 0644); err != nil {
							t.Fatal(err)
						}
					} else {
						image := filepath.Join(base, "image-"+version)
						if err := os.MkdirAll(filepath.Join(image, "usr/share/demo"), 0755); err != nil {
							t.Fatal(err)
						}
						for _, name := range []string{"current", "version-" + version} {
							if err := os.WriteFile(filepath.Join(image, "usr/share/demo", name), []byte(version+"\n"), 0644); err != nil {
								t.Fatal(err)
							}
						}
						selected.BinaryPath = filepath.Join(base, "demo-"+version+".gpkg.tar")
						if err := binpkg.CreateGPKG(context.Background(), binpkg.GPKGCreateRequest{
							Path: selected.BinaryPath, Basename: "demo-" + version, ImageRoot: image,
							Metadata: map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte("demo-" + version), "SLOT": []byte("0"), "EAPI": []byte("8")},
						}); err != nil {
							t.Fatal(err)
						}
					}
					plan := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{selected}}
					if err := Execute(context.Background(), plan, cfg); err != nil {
						t.Fatalf("step %d (%s %s): %v", step+1, selected.Action, version, err)
					}
					if finalized != step+1 {
						t.Fatalf("step %d: got %d finalizations", step+1, finalized)
					}
					if payload, err := os.ReadFile(filepath.Join(root, "usr/share/demo/current")); err != nil || string(payload) != version+"\n" {
						t.Fatalf("step %d payload = %q, %v", step+1, payload, err)
					}
					remaining, err := resolve.LoadResume(cfg.ResumePath)
					if err != nil || len(remaining) != 0 {
						t.Fatalf("committed checkpoint = %v, %v", remaining, err)
					}
				}
				for _, obsolete := range []string{filepath.Join(cfg.Rebuild.VdbDir, "app-misc/demo-1"), filepath.Join(root, "usr/share/demo/version-1")} {
					if _, err := os.Lstat(obsolete); !os.IsNotExist(err) {
						t.Fatalf("upgrade retained %s: %v", obsolete, err)
					}
				}
				// Exercise the actual plan-to-transaction handoff in the opposite
				// direction. A synthetic "update" here could hide a resolver bug.
				g := resolve.NewDepGraph()
				const cp = "app-misc/demo"
				g.AddVersion(cp, "2", "0", "0", true, nil, "amd64").InstalledEAPI = "8"
				candidate := g.AddVersion(cp, "1", "0", "0", false, nil, "amd64")
				candidate.EAPI, candidate.RepositoryPath = "8", repo
				if lane == "source" {
					candidate.Repository = "test"
				}
				options := resolve.DefaultResolveConfig()
				if lane == "binary" {
					info, err := binpkg.ReadInfo(filepath.Join(base, "demo-1.gpkg.tar"))
					if err != nil {
						t.Fatal(err)
					}
					options.UsePkgOnly = true
					options.BinaryInventory = map[string][]*binpkg.BinPkgInfo{cp: {info}}
				}
				plan, err := resolve.Resolve(g, []string{"=app-misc/demo-1"}, options)
				if err != nil || !plan.Verified || len(plan.Install) != 1 || plan.Install[0].MergeType != lane {
					t.Fatalf("downgrade plan %v: %v", plan, err)
				}
				if err := Execute(t.Context(), plan, cfg); err != nil {
					t.Fatal(err)
				}
				if payload, err := os.ReadFile(filepath.Join(root, "usr/share/demo/current")); err != nil || string(payload) != "1\n" {
					t.Fatalf("downgrade payload %q: %v", payload, err)
				}
				for _, obsolete := range []string{filepath.Join(cfg.Rebuild.VdbDir, "app-misc/demo-2"), filepath.Join(root, "usr/share/demo/version-2")} {
					if _, err := os.Lstat(obsolete); !os.IsNotExist(err) {
						t.Fatalf("downgrade retained %s: %v", obsolete, err)
					}
				}
			})
		}
	}
}
