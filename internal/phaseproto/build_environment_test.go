package phaseproto

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// PMS 11.1 and 12.1.1. Check the build host from inside a real phase.
// A target root or an installed snapshot must not supply the worker tools.
func TestPMSBuildEnvironment(t *testing.T) {
	const body = `
check_environment() {
	local name tool version header major minor
	for name in /bin /sbin /usr/bin /usr/sbin; do
		[[ :$PATH: == *:"$name":* ]] || die "missing $name"
	done
	[[ :$PATH: != *:/stale:* && -x ${PATH%%:*}/doins ]] || die "bad helper path"
	[[ $(printenv PATH) == "$PATH" ]] || die "child search path"
	[[ $T == /* && -d $T ]] && printf probe > "$T/writable" || die "temp"
	bash -c '[[ $TMPDIR == /* && -d $TMPDIR ]] && printf child > "$TMPDIR/from-child"' || die "child temp"
	for name in CHOST CBUILD CTARGET; do
		[[ ! -v $name ]] || die "invented $name"
	done
	[[ $LC_ALL == C && $(printenv LC_ALL) == C ]] || die "locale $LC_ALL"
	[[ A < a && A == [[:upper:]] && a != [[:upper:]] ]] || die "ASCII"
	for name in GZIP BZIP BZIP2 CDPATH GREP_OPTIONS GREP_COLOR GLOBIGNORE; do
		[[ ! -v $name ]] || die "inherited $name"
	done
	for tool in sed patch find xargs; do
		[[ $(type -t "$tool") == file ]] || die "$tool shadowed"
		version=$("$tool" --version) || die "$tool version"
		header=${version%%$'\n'*}
		case $tool in
			sed)   major=4 minor=0; [[ $header == *'GNU sed'* ]] || die "$header" ;;
			patch) major=2 minor=7; [[ $header == *'GNU patch'* ]] || die "$header" ;;
			*)     major=4 minor=4; [[ $header == *'GNU findutils'* ]] || die "$header" ;;
		esac
		[[ $header =~ ([0-9]+)\.([0-9]+) ]] || die "$header"
		(( BASH_REMATCH[1] > major || (BASH_REMATCH[1] == major && BASH_REMATCH[2] >= minor) )) || die "too old: $header"
		printf '%s %s\n' "$(type -P "$tool")" "$header" >> "$T/providers" || die
	done
}
pkg_setup() { check_environment; }
pkg_prerm() { check_environment; }
`
	const categories = `
pkg_setup() {
	[[ ! -v LC_ALL ]] && ! printenv LC_ALL >/dev/null || die "LC_ALL should be unset"
	if [[ $PROFILE_CASE == categories ]]; then
		[[ $LC_CTYPE == C && $LC_COLLATE == C && $LANG == en_US.UTF-8 ]] || die "category defaults"
		[[ $(printenv LC_CTYPE) == C && $(printenv LC_COLLATE) == C ]] || die "child categories"
	else
		[[ ! -v LC_CTYPE && ! -v LC_COLLATE && $LANG == C ]] || die "language fallback"
		[[ $(printenv LANG) == C ]] || die "child language"
	fi
	[[ A < a && A == [[:upper:]] && a != [[:upper:]] ]] || die "ASCII"
}`
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, mode := range []string{"native", "prefix", "installed", "locale", "categories", "language"} {
				t.Run(mode, func(t *testing.T) {
					if mode == "categories" || mode == "language" {
						r := phaseStateRequestForEAPI(t, api, categories)
						r.Env = map[string]string{
							"PROFILE_CASE": mode, "ENV_UNSET": "LC_ALL", "LC_ALL": "en_US.UTF-8",
							"LC_CTYPE": "en_US.UTF-8", "LC_COLLATE": "en_US.UTF-8", "LANG": "en_US.UTF-8",
						}
						if mode == "language" {
							r.Env["ENV_UNSET"] += " LC_CTYPE LC_COLLATE"
						}
						runPhaseStateSequence(t, r, false, "pkg_setup")
						return
					}
					r := phaseStateRequestForEAPI(t, api, body)
					r.Env = map[string]string{"GZIP": "bad", "BZIP": "bad", "BZIP2": "bad", "CDPATH": "bad", "GREP_OPTIONS": "bad", "GREP_COLOR": "bad", "GLOBIGNORE": "*"}
					phase := "pkg_setup"
					switch mode {
					case "prefix":
						r.EPrefix = "/opt/gentoo"
						r.RootDir = t.TempDir()
					case "locale":
						r.Env["LC_ALL"] = "en_US.UTF-8"
					case "installed":
						phase = "pkg_prerm"
						r.Environment = filepath.Join(r.TempDir, "installed")
						writeBuildFile(t, r.Environment, "EAPI="+api+"\nexport PATH=/stale:/usr/bin:/bin LC_ALL=POSIX T=/stale TMPDIR=/stale\n"+body, 0600)
					}
					runPhaseStateSequence(t, r, true, phase)
					checkBuildFile(t, filepath.Join(r.TempDir, "writable"), "probe")
					checkBuildFile(t, filepath.Join(r.TempDir, "from-child"), "child")
					providers, err := os.ReadFile(filepath.Join(r.TempDir, "providers"))
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("phase tools\n%s", providers)
					if mode == "locale" {
						tabletest.Feature(t, api, "Sane LC_CTYPE and LC_COLLATE?", "Yes")
					}
				})
			}
		})
	}
}
