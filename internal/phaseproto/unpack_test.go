package phaseproto

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

func TestPMSUnpack(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			t.Run("paths", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, `src_unpack() {
					unpack sample.gz
					[[ $(<sample) == dist ]] || die "local file shadowed DISTDIR"
					unpack ./sample.gz
					[[ $(<sample) == local ]] || die "ignored explicit path"
					unpack "./.hidden/with space.Z" "$DISTDIR/order.gz"
				}`)
				dist := t.TempDir()
				r.Env = map[string]string{"DISTDIR": dist}
				hidden := filepath.Join(r.WorkDir, ".hidden")
				if err := os.Mkdir(hidden, 0700); err != nil {
					t.Fatal(err)
				}
				for path, body := range map[string]string{filepath.Join(dist, "sample.gz"): "dist", filepath.Join(r.WorkDir, "sample.gz"): "local", filepath.Join(hidden, "with space.Z"): "hidden", filepath.Join(dist, "order.gz"): "last"} {
					writeBuildFile(t, path, string(gzipBytes(t, []byte(body))), 0600)
				}
				runPhaseStateSequence(t, r, false, "src_unpack")
				checkBuildFile(t, filepath.Join(r.WorkDir, "with space"), "hidden")
				checkBuildFile(t, filepath.Join(r.WorkDir, "order"), "last")
				tabletest.Feature(t, api, "Supports absolute and relative paths?", "Yes")
				tabletest.Feature(t, api, "Case-insensitive matching?", "Yes")
			})
			t.Run("permissions", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, "")
				dist := t.TempDir()
				r.Env = map[string]string{"DISTDIR": dist, "A": "file.tar"}
				writeBuildFile(t, filepath.Join(dist, "file.tar"), string(sourceTar(t, map[string]string{"archive-file": "from tar"})), 0644)
				outside := filepath.Join(dist, "outside")
				writeBuildFile(t, outside, "stay", 0600)
				if err := os.Symlink(outside, filepath.Join(r.WorkDir, "link")); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(r.WorkDir, ".tree")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(dir, "bin")
				writeBuildFile(t, file, "bin", 0700)
				for path, mode := range map[string]os.FileMode{file: 0732, dir: 0700, r.WorkDir: 0700} {
					if err := os.Chmod(path, mode); err != nil {
						t.Fatal(err)
					}
				}
				runPhaseStateSequence(t, r, false, "src_unpack")
				for path, mode := range map[string]os.FileMode{file: 0754, dir: 0755, r.WorkDir: 0700, outside: 0600, filepath.Join(r.WorkDir, "archive-file"): 0644} {
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					if info.Mode().Perm() != mode || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
						t.Errorf("%s: mode %o owner %d, want %o owned by worker", path, info.Mode().Perm(), info.Sys().(*syscall.Stat_t).Uid, mode)
					}
				}
			})
			t.Run("formats", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, "")
				dist := t.TempDir()
				var names []string
				want := map[string]string{}
				put := func(name string, data []byte) {
					writeBuildFile(t, filepath.Join(dist, name), string(data), 0644)
					names = append(names, name)
				}
				compress := func(data []byte, cmd string, args ...string) []byte {
					c := exec.CommandContext(t.Context(), cmd, args...)
					c.Stdin = bytes.NewReader(data)
					b, err := c.Output()
					if err != nil {
						t.Fatal(err)
					}
					return b
				}
				for _, suffix := range []string{"tar.z", "TGZ", "tar.bZ", "TbZ", "tbz2", "tar.bz2", "tAr.LZMA", "TaR.Xz", "TXZ", "tar.zst", "LzMa", "xZ", "bz", "BZ2", "gz", "z", "ZIP", "JAR"} {
					name := "result-" + suffix
					want[name] = suffix
					body := []byte(suffix)
					lower := strings.ToLower(suffix)
					if strings.HasPrefix(lower, "t") {
						body = sourceTar(t, map[string]string{name: suffix})
					}
					switch lower {
					case "tar.z", "tgz", "gz", "z":
						body = gzipBytes(t, body)
					case "tar.bz", "tbz", "tbz2", "tar.bz2", "bz", "bz2":
						body = compress(body, "bzip2", "-c")
					case "tar.lzma", "lzma":
						body = compress(body, "xz", "--format=lzma", "-c")
					case "tar.zst":
						body = compress(body, "zstd", "-qc")
					case "tar.xz", "txz", "xz":
						body = compress(body, "xz", "-c")
					case "zip", "jar":
						var buf bytes.Buffer
						w := zip.NewWriter(&buf)
						f, err := w.Create(name)
						if err != nil {
							t.Fatal(err)
						}
						if _, err = f.Write(body); err != nil {
							t.Fatal(err)
						}
						if err = w.Close(); err != nil {
							t.Fatal(err)
						}
						body = buf.Bytes()
					}
					put(name+"."+suffix, body)
				}
				r.Env = map[string]string{"DISTDIR": dist, "A": strings.Join(names, " ")}
				runPhaseStateSequence(t, r, false, "src_unpack")
				for name, suffix := range want {
					checkBuildFile(t, filepath.Join(r.WorkDir, name), suffix)
				}
				tabletest.Feature(t, api, ".xz?", "Yes")
				tabletest.Feature(t, api, ".tar.xz?", "Yes")
				tabletest.Feature(t, api, ".txz?", "Yes")
			})
			t.Run("ar", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, `src_unpack() {
	default
	[[ ! -e extracted && -f data.tar.zst ]] || die "premature payload extraction"
	unpack ./data.tar.zst
}`)
				dist := t.TempDir()
				zstd := exec.CommandContext(t.Context(), "zstd", "-qc")
				zstd.Stdin = bytes.NewReader(sourceTar(t, map[string]string{"extracted": "payload"}))
				data, err := zstd.Output()
				if err != nil {
					t.Fatal(err)
				}
				writeBuildFile(t, filepath.Join(dist, "data.tar.zst"), string(data), 0644)
				writeBuildFile(t, filepath.Join(dist, "object.o"), "obj", 0644)
				for archive, member := range map[string]string{"lib.A": "object.o", "bundle.deb": "data.tar.zst"} {
					c := exec.CommandContext(t.Context(), "ar", "rc", archive, member)
					c.Dir = dist
					if out, err := c.CombinedOutput(); err != nil {
						t.Fatalf("%v %s", err, out)
					}
				}
				r.Env = map[string]string{"DISTDIR": dist, "A": "lib.A bundle.deb"}
				runPhaseStateSequence(t, r, false, "src_unpack")
				checkBuildFile(t, filepath.Join(r.WorkDir, "object.o"), "obj")
				checkBuildFile(t, filepath.Join(r.WorkDir, "extracted"), "payload")
			})
			t.Run("deb-fallback", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, `ar() { echo "non-GNU implementation"; }
deb2targz() {
	[[ -L $1 && $(<"$1") == fixture ]] || return 2
	printf member > "${1%.deb}.tar.xz"
}`)
				dist := t.TempDir()
				writeBuildFile(t, filepath.Join(dist, "bundle.deb"), "fixture", 0644)
				r.Env = map[string]string{"DISTDIR": dist, "A": "bundle.deb"}
				runPhaseStateSequence(t, r, false, "src_unpack")
				checkBuildFile(t, filepath.Join(r.WorkDir, "data.tar.xz"), "member")
				for _, dir := range []string{dist, r.WorkDir} {
					if ents, err := os.ReadDir(dir); err != nil || len(ents) != 1 {
						t.Errorf("unexpected files in %s: %v %v", dir, ents, err)
					}
				}
			})
			t.Run("legacy", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, `7z() { echo "7z:${!#}" >> "$T/tools"; }
unrar() { echo "rar:${!#}" >> "$T/tools"; }
lha() { echo "lha:${!#}" >> "$T/tools"; }`)
				dist := t.TempDir()
				for _, f := range []string{"one.7Z", "two.RaR", "three.LhA", "four.lzh"} {
					writeBuildFile(t, filepath.Join(dist, f), "archive", 0644)
				}
				r.Env = map[string]string{"DISTDIR": dist, "A": "one.7Z two.RaR three.LhA four.lzh"}
				runPhaseStateSequence(t, r, false, "src_unpack")
				log := filepath.Join(r.TempDir, "tools")
				if api == "7" {
					checkBuildFile(t, log, "7z:"+dist+"/one.7Z\nrar:"+dist+"/two.RaR\nlha:"+dist+"/three.LhA\nlha:"+dist+"/four.lzh\n")
				} else if _, err := os.Stat(log); !os.IsNotExist(err) {
					t.Errorf("unexpected legacy extraction: %v", err)
				}
				if api != "7" {
					for _, suffix := range []string{".7z?", ".rar?", ".lha?"} {
						tabletest.Feature(t, api, suffix, "No")
					}
				}
			})
			t.Run("corrupt", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, `src_unpack() { unpack broken.GZ; touch "$T/continued"; }`)
				dist := t.TempDir()
				r.Env = map[string]string{"DISTDIR": dist}
				writeBuildFile(t, filepath.Join(dist, "broken.GZ"), "corrupt", 0644)
				writeBuildFile(t, filepath.Join(r.WorkDir, "broken"), "preserved", 0644)
				r.ID, r.Command, r.Phase = "corrupt", "run_phase", "src_unpack"
				if events, err := runConstraintWorker(t, r); err == nil {
					t.Fatalf("accepted corrupt input: %+v", events)
				}
				if _, err := os.Stat(filepath.Join(r.TempDir, "continued")); !os.IsNotExist(err) {
					t.Errorf("continued after unpack: %v", err)
				}
				checkBuildFile(t, filepath.Join(r.WorkDir, "broken"), "preserved")
			})
		})
	}
}
