package phaseproto

import "testing"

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
			"traversal": `src_install() {
	dodir /src /other /other/nested
	printf sentinel > "$ED/other/nested/file" || die
	chmod 0600 "$ED/other/nested/file" || die
	local name=$'/src/name\n'
	printf sentinel > "$ED$name" || die
	fperms 0600 "$name"
	[[ $(stat -c %a "$ED$name") == 600 ]] || die "truncated operand"
	dosym ../other /src/pointer
	dosym src /alias
	dosym ../other/nested/file /src/file
	fowners -RH "$UID" /alias
	fowners -RL "$UID" /src
	fperms -RL 0751 /src
	[[ $(stat -c %a "$ED/other/nested/file") == 751 ]] || die "skipped internal link"
	dosym "$T" /other/nested/outside
	nonfatal fowners -RL "$UID" /src && die "followed second hop"
	nonfatal fperms -RL 0700 /alias && die "followed second hop"
	[[ $(stat -c %a "$ED/src") == 751 ]] || die "partial update"
	fowners -RLH "$UID" /alias
	fowners -RL -P "$UID" /other
	fowners -RHh "$UID" /other
	fperms -RH 0755 /alias
}`,
			"nofollow": `src_install() {
	mkdir -p "$T/unrelated" || die
	printf sentinel > "$T/unrelated/file" || die
	chmod 0600 "$T/unrelated/file" || die
	dosym "$T/unrelated" /link
	nonfatal fperms -Rh 0755 /link && die "walked outside via -Rh"
	[[ $(stat -c %a "$T/unrelated/file") == 600 ]] || die "outside mode"
	nonfatal fowners -RhH "$UID" /link && die "walked outside via -RhH"
	fowners -RPh "$UID" /link
	dodir /dir
	dosym "$T/unrelated/file" /dir/file
	nonfatal fowners -RH "$UID" /dir && die "outside nested reference"
	nonfatal fperms -RH --dereference 0755 /dir && die "followed nested link"
	fperms -RH 0755 /dir
	[[ $(stat -c %a "$T/unrelated/file") == 600 ]] || die "outside file"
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

// Check the image in the phase, before optional documentation compression.
func TestPMSInstallPayload(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"native", "prefix"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				r := stagedBuild(t, api, `src_install() {
	check_file() {
		local file=$ED/$1
		[[ -f $file && ! -L $file && $(<"$file") == "$2" ]] || die "wrong payload $1"
		[[ $(stat -c %a "$file") == "$3" ]] || die "wrong mode $1"
	}
	mkdir -p include/sub || die
	printf initial > sample || die
	dobin sample
	dosbin sample
	printf updated > sample || die
	dobin sample
	dosbin sample
	check_file usr/bin/sample updated 755
	check_file usr/sbin/sample updated 755
	for file in "$ED"/usr/{bin,sbin}/sample; do
		[[ $(stat -c %u:%g "$file") == "$UID:$(id -g)" ]] || die "wrong owner"
	done
	printf info > sample.info || die
	doinfo sample.info
	check_file usr/share/info/sample.info info 644
	printf api > include/sub/a.h || die
	doheader -r include
	check_file usr/include/include/sub/a.h api 644
	printf manual > probe.1 || die
	doman probe.1
	check_file usr/share/man/man1/probe.1 manual 644
	if [[ $EAPI != 9 ]]; then
		printf message > it.mo || die
		domo it.mo
		check_file "usr/share/locale/it/LC_MESSAGES/$PN.mo" message 644
	fi
	keepdir "/var/lib/empty dir"
	local markers=( "$ED/var/lib/empty dir"/.keep* )
	[[ ${#markers[@]} == 1 && -f ${markers[0]} && ! -s ${markers[0]} ]] || die "keepdir"
}`)
				if mode == "prefix" {
					r.EPrefix = "/opt/prefix"
				}
				runPhaseStateSequence(t, r, false, "src_install")
			})
		}
	}
}
