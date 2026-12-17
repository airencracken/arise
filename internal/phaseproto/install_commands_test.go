package phaseproto

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// PMS 12.3.9–10. Observe actual results inside src_install, before compression
// and empty-directory cleanup can alter the image.
func TestPMSInstallCommands(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, name := range []string{"data", "data-prefix", "library", "library-prefix", "manual", "manual-prefix", "relative", "relative-prefix", "stdin", "terminal", "destinations", "redirect"} {
				t.Run(name, func(t *testing.T) {
					body := installProbes[strings.TrimSuffix(name, "-prefix")]
					if body == "" {
						t.Fatal("missing install probe")
					}
					r := stagedBuild(t, api, "src_install() {\n"+body+"\n}")
					if strings.HasSuffix(name, "-prefix") {
						r.EPrefix = "/opt/gentoo"
					}
					r.Env = map[string]string{"ABI": "amd64", "LIBDIR_amd64": "lib64", "DISTDIR": t.TempDir()}
					if name == "terminal" {
						// Record a forbidden read without blocking on the pty.
						writeBuildFile(t, filepath.Join(r.TempDir, "cat"), `#!/bin/sh
if test -t 0; then
	printf called >> "${0%/*}/called"
	printf payload
else
	exec /bin/cat "$@"
fi
`, 0755)
					}
					runPhaseStateSequence(t, r, false, "src_install")
					switch name {
					case "data":
						tabletest.Feature(t, api, "Supports dodoc -r?", "Yes")
						tabletest.Feature(t, api, "doins supports symlinks?", "Yes")
						if api != "9" {
							tabletest.Feature(t, api, "Destination path", "/usr/share/locale")
						}
					case "stdin":
						tabletest.Feature(t, api, "Supports doheader and newheader?", "Yes")
						tabletest.Feature(t, api, "new* can read from stdin?", "Yes")
					case "manual":
						tabletest.Feature(t, api, "Language detection by filename?", "Yes")
						tabletest.Feature(t, api, "Option -i18n takes precedence?", "Yes")
					case "relative":
						if api != "7" {
							tabletest.Feature(t, api, "dosym supports creation of relative paths?", "Yes")
						}
					}
				})
			}
		})
	}
}

var installProbes = map[string]string{
	"data": `
	mkdir -p docs/sub || die
	printf deep > docs/sub/file || die
	dodoc -r docs
	[[ $(<"$ED/usr/share/doc/$PF/docs/sub/file") == deep ]] || die "recursive docs"
	if [[ $EAPI != 9 ]]; then
		printf translated > fr.mo || die
		MOPREFIX=probe domo fr.mo
		[[ $(<"$ED/usr/share/locale/fr/LC_MESSAGES/probe.mo") == translated ]] || die "locale destination"
	fi
	printf payload > "$DISTDIR/file" || die
	mkdir -p tree/.hidden || die
	ln -s missing tree/.hidden/dangling || die
	ln -s .hidden tree/directory || die
	ln -s "$DISTDIR/file" tree/absolute || die
	insinto /data
	diropts -m0710
	doins -r tree
	[[ $(readlink "$ED/data/tree/.hidden/dangling") == missing ]] || die "recursive link"
	[[ $(readlink "$ED/data/tree/directory") == .hidden ]] || die "directory link"
	[[ $(stat -c %a "$ED/data/tree/.hidden") == 710 ]] || die "directory mode"
	[[ $(readlink "$ED/data/tree/absolute") == "$DISTDIR/file" ]] || die "absolute link"
	newins tree/absolute renamed
	newins tree/.hidden/dangling renamed
	[[ $(readlink "$ED/data/renamed") == missing ]] || die "renamed link"
	[[ $(< "$DISTDIR/file") == payload ]] || die "target changed"`,
	"library": `
	insopts -m0600
	into /opt/libs
	printf data > file.so.1 || die
	ln -s file.so.1 file.so || die
	ln -s "$PWD/file.so" alias.so || die
	ln -s "$EPREFIX/opt/shared/archive" other.a || die
	ln -s missing absent.a || die
	dolib.so file.so.1 file.so alias.so
	dolib.a other.a
	newlib.so file.so renamed.so
	newlib.a file.so.1 archive.a
	newlib.a absent.a renamed.a
	local dir=$ED/opt/libs/lib64
	[[ $(stat -c %a "$dir/file.so.1") == 755 && $(stat -c %a "$dir/archive.a") == 644 ]] || die "library mode"
	[[ $(readlink "$dir/renamed.so") == file.so.1 && $(readlink "$dir/file.so") == file.so.1 ]] || die "shared link"
	[[ $(readlink "$dir/alias.so") == file.so ]] || die "chain"
	[[ $(readlink "$dir/other.a") == ../../shared/archive ]] || die "installed target"
	[[ $(readlink "$dir/renamed.a") == missing ]] || die "absent target"`,
	"manual": `
	for f in foo.pl.1 lib.pt_BR.3p upper.PL.1 lower.pt_br.5; do
		printf man > "$f" || die
	done
	doman foo.pl.1 lib.pt_BR.3p upper.PL.1 lower.pt_br.5
	doman -i18n=it foo.pl.1 -i18n= lib.pt_BR.3p
	newman foo.pl.1 renamed.fr.1
	for f in pl/man1/foo.1 pt_BR/man3/lib.3p man1/upper.PL.1 man5/lower.pt_br.5 it/man1/foo.pl.1 man3/lib.pt_BR.3p fr/man1/renamed.1; do
		[[ $(stat -c %a "$ED/usr/share/man/$f") == 644 ]] || die "$f"
	done`,
	"relative": `
	nonfatal dosym -r relative /link && die "accepted relative target"
	if [[ $EAPI == 7 ]]; then
		nonfatal dosym -r /target /link && die "EAPI 7 accepted -r"
		return 0
	fi
	local name link want target="/opt/my app/./old/../bin/tool"
	for name in "/root-link" "usr//lib/./link name" "/opt/my app/bin/here"; do
		link=$(realpath -m -s "/${name#/}") || die
		want=$(realpath -m -s --relative-to="$(dirname "$link")" "$target") || die
		dosym -r "$target" "$name"
		[[ $(readlink "$ED$link") == "$want" ]] || die "listing 12.2: $name"
	done`,
	"destinations": `
	readonly path=original destination=original
	for cmd in into insinto exeinto docinto diropts insopts exeopts; do
		[[ $(type -t "$cmd") == function ]] || die "$cmd"
	done
	into /opt/tools
	insinto /opt/data
	docinto tips
	exeinto /opt/run
	[[ $path == original && $destination == original ]] || die
	for dir in opt/tools opt/data usr/share/doc/$PF/tips opt/run; do
		[[ -d $ED/$dir ]] || die "$dir"
	done`,
	"redirect": `
	insinto /data
	rmdir "$ED/data" || die
	ln -s "$T" "$ED/data" || die
	printf data > file || die
	nonfatal newins file leaked && die "followed replaced destination"
	nonfatal dodir /data/subdir && die "followed intermediate symlink"
	[[ ! -e $T/leaked && ! -e $T/subdir ]] || die "escaped image"`,
	"terminal": `
	exec 9<>/dev/ptmx || die
	[[ -t 9 ]] || die "missing terminal"
	local cmd
	for cmd in newbin newconfd newdoc newenvd newexe newheader newinitd newins newlib.a newlib.so newman newsbin; do
		PATH="$T:$PATH" nonfatal "$cmd" - target.1 <&9 && die "$cmd accepted terminal"
		[[ ! -e $T/called ]] || die "$cmd read terminal"
	done
	exec 9>&-`,
	"stdin": `
	printf header > sample.h || die
	doheader sample.h
	[[ $(<"$ED/usr/include/sample.h") == header ]] || die "installed header"
	insinto /data
	local spec cmd file
	for spec in newbin:usr/bin newconfd:etc/conf.d newdoc:usr/share/doc/$PF newenvd:etc/env.d newexe:usr/bin newheader:usr/include newinitd:etc/init.d newins:data newlib.a:usr/lib64 newlib.so:usr/lib64 newman:usr/share/man/man1 newsbin:usr/sbin; do
		cmd=${spec%%:*}
		file=$ED/${spec#*:}/probe-$cmd.1
		printf payload | "$cmd" - "probe-$cmd.1" || die "$cmd"
		[[ $(< "$file") == payload ]] || die "$file"
	done`,
}
