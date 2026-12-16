EAPI=7
SLOT=0
LICENSE=MIT
KEYWORDS="~amd64"
DESCRIPTION="Build state"
HOMEPAGE="https://example.org/"
pkg_setup() {
	export PROBE_LAYOUT="invariant data"
	export SSH_SUPPORTED_FORMATS="invariant data"
	export XDG_DATA_LAYOUT="invariant data"
	export XDG_CONFIG_FORMAT="invariant data"
	export DISTCC_HELPERS="invariant data"
	export CCACHE_TESTS="invariant data"
}
src_unpack() {
	printf "%s|%s|%s\n" PROBE_LAYOUT "${PROBE_LAYOUT-unset}" "$(printenv PROBE_LAYOUT)" >> "$T/state.result" || die
	printf "%s|%s|%s\n" SSH_SUPPORTED_FORMATS "${SSH_SUPPORTED_FORMATS-unset}" "$(printenv SSH_SUPPORTED_FORMATS)" >> "$T/state.result" || die
	printf "%s|%s|%s\n" XDG_DATA_LAYOUT "${XDG_DATA_LAYOUT-unset}" "$(printenv XDG_DATA_LAYOUT)" >> "$T/state.result" || die
	printf "%s|%s|%s\n" XDG_CONFIG_FORMAT "${XDG_CONFIG_FORMAT-unset}" "$(printenv XDG_CONFIG_FORMAT)" >> "$T/state.result" || die
	printf "%s|%s|%s\n" DISTCC_HELPERS "${DISTCC_HELPERS-unset}" "$(printenv DISTCC_HELPERS)" >> "$T/state.result" || die
	printf "%s|%s|%s\n" CCACHE_TESTS "${CCACHE_TESTS-unset}" "$(printenv CCACHE_TESTS)" >> "$T/state.result" || die
}
