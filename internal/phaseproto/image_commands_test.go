package phaseproto

import (
	"testing"
)

// PMS 12.3.9–11 and 12.3.17. Test changes to the actual image rather
// than inspecting the worker's lists or the arguments to an install stub.
func TestPMSImageCommands(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for name, probe := range map[string]string{
			"attributes": `src_install() {
	dodir "/dir with space"
	printf a > "$ED/dir with space/a" || die
	printf b > "$ED/b" || die
	fperms 0710 "/dir with space/a"
	fperms --reference="/dir with space/a" /b
	[[ $(stat -c %a "$ED/b") == 710 ]] || die "reference"
	fperms -x /b
	[[ $(stat -c %a "$ED/b") == 600 ]] || die "symbolic"
	fowners --reference=/b "/dir with space/a"
	fowners "$UID:$(id -g)" /b
	dosym b /inside
	fperms 0640 /inside
	[[ $(stat -c %a "$ED/b") == 640 ]] || die "internal target"
}`,
			"boundary": `src_install() {
	printf sentinel > "$T/outside" || die
	chmod 0600 "$T/outside" || die
	dosym "$T/outside" /link
	nonfatal fperms 0777 /link && die "changed outside mode"
	[[ $(stat -c %a "$T/outside") == 600 ]] || die "outside mode"
	nonfatal fowners "$UID" /link && die "accepted outside owner"
	fowners -h "$UID" /link
	dosym missing /dangling
	fowners --no-dereference "$UID" /dangling
	dodir /nested
	fowners -RL "$UID" /nested
	dosym "$T/outside" /nested/other
	nonfatal fowners -RL "$UID" /nested && die "recursive traversal"
	nonfatal fperms --reference=/link /nested && die "reference outside image"
	nonfatal fperms 0777 /nested /link && die "accepted invalid second path"
	[[ $(stat -c %a "$ED/nested") == 755 ]] || die "partial mode change"
}`,
			"case": `src_install() {
	dodir /doc
	printf '%0300d' 1 > "$ED/doc/Guide" || die
	printf '%0300d' 2 > "$ED/doc/guide" || die
	docompress /doc
	docompress -x /doc/Guide
	shopt -s nocasematch
}
pkg_preinst() {
	[[ -f $ED/doc/guide.gz && -f $ED/doc/Guide ]] || die "case-sensitive selection"
}`,
			"staging": `readonly path relative part clean mode target name key suffix files item parent roots
src_install() {
	dodir /doc
	printf '%0300d' 1 > "$ED/doc/manual" || die
	dosym manual /doc/current
	docompress /doc
	dostrip -x /doc
}
pkg_preinst() {
	[[ -f $ED/doc/manual.gz && -L $ED/doc/current.gz ]] || die "selection or link"
}`,
			"defaults": `readonly implementation separator patch_file directory basename tagfile diagnostic target status patches options
src_prepare() {
	printf 'old\n' > file || die
	printf '%s\n' '--- a/file' '+++ b/file' '@@ -1 +1 @@' -old +new > edit.patch || die
	PATCHES=( edit.patch )
	default || die "default prepare"
	[[ $(<file) == new ]] || die "patch missing"
}
src_test() {
	printf 'check:\n\t@touch passed\n' > Makefile || die
	default || die "default test"
	[[ -f passed ]] || die "test missing"
}`,
		} {
			t.Run(api+"/"+name, func(t *testing.T) {
				r := stagedBuild(t, api, probe)
				r.EPrefix = "/opt/prefix"
				switch name {
				case "defaults":
					runPhaseStateSequence(t, r, true, "src_prepare", "src_test")
				case "case", "staging":
					runPhaseStateSequence(t, r, false, "src_install", "pkg_preinst")
				default:
					runPhaseStateSequence(t, r, false, "src_install")
				}
			})
		}
	}
}
