package phaseproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDestinationSelectionCreatesDirectoriesWithoutChangingExistingModes(t *testing.T) {
	request := phaseStateRequest(t, `src_install() {
	diropts -m0700
	for helper in into insinto exeinto; do
		"$helper" "/opt/$helper"
		[[ -d $ED/opt/$helper ]] || die 'destination selection did not create its directory'
		[[ $(stat -c %a "$ED/opt/$helper") == 755 ]] || die 'destination selection used diropts'
		chmod 750 "$ED/opt/$helper" || die
		"$helper" "/opt/$helper"
		[[ $(stat -c %a "$ED/opt/$helper") == 750 ]] || die 'destination selection changed an existing mode'
	done
	printf payload > input
	insinto /opt/insinto
	doins input
	newins input renamed
	[[ $(stat -c %a "$ED/opt/insinto") == 750 ]] || die 'file installation changed the existing directory mode'
}`)
	if err := os.MkdirAll(request.SourceDir, 0755); err != nil {
		t.Fatal(err)
	}
	runPhaseStateSequence(t, request, true, "src_install")
}

func TestLibraryHelpersUseProfileABILayout(t *testing.T) {
	for _, test := range []struct {
		name, abi, libdir, want string
	}{
		{"amd64", "amd64", "lib64", "lib64"},
		{"x86 modern layout", "x86", "lib", "lib"},
		{"x86 symlink layout", "x86", "lib32", "lib32"},
		{"x32", "x32", "libx32", "libx32"},
		{"arm64", "arm64", "lib64", "lib64"},
		{"mips n32", "n32", "lib32", "lib32"},
		{"riscv nested layout", "lp64d", "lib64/lp64d", "lib64/lp64d"},
		{"custom profile layout", "x86", "custom/lib", "custom/lib"},
		{"missing ABI directory", "amd64", "", "lib"},
		{"missing ABI", "", "lib64", "lib"},
		{"explicitly empty ABI", "", "lib64", "lib64"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := phaseStateRequest(t, `src_configure() { econf --prefix=/opt/probe; }
src_install() {
	printf '%s' "$(get_libdir)" > "$T/libdir"
	printf archive > archive.a
	printf shared > shared.so
	into /opt/probe
	dolib.a archive.a
	newlib.a archive.a renamed.a
	dolib.so shared.so
	newlib.so shared.so renamed.so
}`)
			request.Env = map[string]string{"DEFAULT_ABI": "amd64"}
			// PMS algorithms 12.2 and 12.4 distinguish unset from set but empty.
			if test.name != "missing ABI" {
				request.Env["ABI"] = test.abi
			}
			if test.libdir != "" {
				request.Env["LIBDIR_"+test.abi] = test.libdir
			}
			if err := os.MkdirAll(request.SourceDir, 0755); err != nil {
				t.Fatal(err)
			}
			configure := "#!/bin/sh\nif [ \"$1\" = --help ]; then exit 0; fi\nprintf '%s\\n' \"$@\" > \"$T/configure.args\"\n"
			if err := os.WriteFile(filepath.Join(request.SourceDir, "configure"), []byte(configure), 0755); err != nil {
				t.Fatal(err)
			}
			runPhaseStateSequence(t, request, true, "src_configure", "src_install")
			observed, err := os.ReadFile(filepath.Join(request.TempDir, "libdir"))
			if err != nil || string(observed) != test.want {
				t.Fatalf("get_libdir = %q, %v; want %q", observed, err, test.want)
			}
			arguments, err := os.ReadFile(filepath.Join(request.TempDir, "configure.args"))
			// econf only adds --libdir when the ABI directory exists.
			// get_libdir and the library installers separately default to lib.
			valid := !strings.Contains(string(arguments), "--libdir=")
			if _, set := request.Env["ABI"]; set && test.libdir != "" {
				valid = strings.Contains(string(arguments), "--libdir=/opt/probe/"+test.want+"\n")
			}
			if err != nil || !valid {
				t.Fatalf("configure library directory differs: %v\n%s", err, arguments)
			}
			for name, want := range map[string]string{"archive.a": "archive", "renamed.a": "archive", "shared.so": "shared", "renamed.so": "shared"} {
				installed, err := os.ReadFile(filepath.Join(request.ImageDir, "opt/probe", test.want, name))
				if err != nil || string(installed) != want {
					t.Fatalf("installed %s = %q, %v; want %q", name, installed, err, want)
				}
			}
		})
	}
}

// PMS 7/8 algorithm 12.3 applies to the four external library helpers.
// PMS 9 switches to algorithm 12.4, the same rule as get_libdir.
func TestPMSLibraryDestination(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct{ name, env, legacy, lookup string }{
			{"override", "ABI=x LIBDIR_x=libx CONF_LIBDIR_OVERRIDE=custom/lib", "custom/lib", "libx"},
			{"blank", "ABI=x LIBDIR_x=libx CONF_LIBDIR_OVERRIDE=", "", "libx"},
			{"configured", "CONF_LIBDIR=libconf", "libconf", "lib"},
			{"fallback", "DEFAULT_ABI=x LIBDIR_x=libx CONF_LIBDIR=libconf", "libx", "lib"},
			{"active", "ABI=a DEFAULT_ABI=x LIBDIR_x=libx LIBDIR_a=liba", "liba", "liba"},
			{"default", "ABI=default LIBDIR_default=ignored CONF_LIBDIR=libconf", "libconf", "ignored"},
			{"unset", "LIBDIR_default=ignored", "lib", "lib"},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				r := phaseStateRequestForEAPI(t, api, `S=$WORKDIR
src_install() {
	printf payload > lib.a || die
	printf payload > lib.so || die
	into /opt/test
	get_libdir > "$T/query" || die
	dolib.a lib.a
	dolib.so lib.so
	newlib.a lib.a renamed.a
	newlib.so lib.so renamed.so
}`)
				r.Env = map[string]string{}
				for _, pair := range strings.Fields(tc.env) {
					key, value, _ := strings.Cut(pair, "=")
					r.Env[key] = value
				}
				runPhaseStateSequence(t, r, false, "src_install")
				checkBuildFile(t, filepath.Join(r.TempDir, "query"), tc.lookup+"\n")
				dir := tc.legacy
				if api == "9" {
					dir = tc.lookup
				}
				for _, name := range []string{"lib.a", "lib.so", "renamed.a", "renamed.so"} {
					checkBuildFile(t, filepath.Join(r.ImageDir, "opt/test", dir, name), "payload")
				}
			})
		}
	}
}
