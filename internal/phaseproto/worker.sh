#!/usr/bin/env bash

# Move the optional console above the fixed protocol descriptors.
if [[ ${___ARISE_CONFIG_CONSOLE-} == 1 ]]; then
	exec {___ARISE_CONFIG_INPUT}<&3 {___ARISE_CONFIG_OUTPUT}>&4 {___ARISE_CONFIG_ERROR}>&5 4>&- 5>&- || exit 1
	unset ___ARISE_CONFIG_CONSOLE
fi
# Leave low descriptors free for eclasses. Keep the executable open across
# command substitutions even if the launch directory is private to root.
if [[ ${___ARISE_QUERY_FD-} ]]; then
	exec {___ARISE_QUERY_EXEC}<&"$___ARISE_QUERY_FD"- || exit 1
	unset ___ARISE_QUERY_FD
	readonly ___ARISE_QUERY_HELPER=/proc/self/fd/$___ARISE_QUERY_EXEC
fi
# Keep the control channel separate from package stdin, including while
# sourcing eclasses. Close it before calling any package phase.
exec 3>&1 {___ARISE_DECISION_FD}<&0 </dev/null || exit 1
readonly ___ARISE_WORKER_PID=$BASHPID
___ARISE_SEQUENCE_FILE=
___ARISE_LOG_FILE=
___ARISE_DIE_FILE=
___ARISE_COMMAND_DIR=
# Invoked by the EXIT trap.
# shellcheck disable=SC2329
___arise_cleanup_worker_temporaries() {
	if [[ $BASHPID == "$___ARISE_WORKER_PID" && ${___ARISE_RESULT_EMITTED-} != 1 && -f $___ARISE_SEQUENCE_FILE ]]; then
		if [[ -f $___ARISE_LOG_FILE ]]; then
			___arise_drain_log < "$___ARISE_LOG_FILE"
		fi
		___arise_emit '"kind":"result","exit_code":1'
	fi
  [[ -z $___ARISE_SEQUENCE_FILE ]] || rm -f -- "$___ARISE_SEQUENCE_FILE"
  [[ -z $___ARISE_LOG_FILE ]] || rm -f -- "$___ARISE_LOG_FILE"
  [[ -z ${___ARISE_COMMAND_DIR-} ]] || /bin/rm -rf -- "$___ARISE_COMMAND_DIR"
  [[ -z $___ARISE_DIE_FILE ]] || rm -f -- "$___ARISE_DIE_FILE"
  [[ -z ${___ARISE_NORMALIZED_SNAPSHOT-} ]] || rm -f -- "$___ARISE_NORMALIZED_SNAPSHOT"
}
trap ___arise_cleanup_worker_temporaries EXIT
___ARISE_SEQUENCE_FILE=$(mktemp) || {
  printf 'phase worker: cannot create sequence file\n' >&2
  exit 1
}
printf '0\n' > "$___ARISE_SEQUENCE_FILE"
declare -A ___ARISE_IUSE_DOMAIN=() ___ARISE_ENABLED_USE=()
___ARISE_INDEXED_USE=''
declare -A ___ARISE_INHERITING=()
declare -A ___ARISE_INHERITED=()
declare -A ___ARISE_ECLASS_METADATA=()
declare -a ___ARISE_PHASE_NAMES=(
	pkg_pretend pkg_setup src_unpack src_prepare src_configure src_compile src_test src_install
	pkg_preinst pkg_postinst pkg_prerm pkg_postrm pkg_config pkg_info pkg_nofetch
)
# Replace whole spans in Bash. Indexing every byte separately is quadratic
# for generated metadata such as the large TeX Live SRC_URI lists. The result
# stays in the worker so emitting a field does not need a subshell.
___arise_escape_json() {
	local LC_ALL=C ___ARISE_LOG_S=$1 ___ARISE_LOG_CODE ___ARISE_LOG_CH ___ARISE_LOG_ESCAPED
	___ARISE_LOG_S=${___ARISE_LOG_S//\\/\\\\}
	___ARISE_LOG_S=${___ARISE_LOG_S//\"/\\\"}
	___ARISE_LOG_S=${___ARISE_LOG_S//$'\n'/\\n}
	___ARISE_LOG_S=${___ARISE_LOG_S//$'\r'/\\r}
	___ARISE_LOG_S=${___ARISE_LOG_S//$'\t'/\\t}
	if [[ $___ARISE_LOG_S == *[$'\001'-$'\037']* ]]; then
		for ((___ARISE_LOG_CODE=1;___ARISE_LOG_CODE<32;___ARISE_LOG_CODE++)); do
			printf -v ___ARISE_LOG_CH '\\%03o' "$___ARISE_LOG_CODE" || return
			printf -v ___ARISE_LOG_CH '%b' "$___ARISE_LOG_CH" || return
			[[ $___ARISE_LOG_S == *"$___ARISE_LOG_CH"* ]] || continue
			printf -v ___ARISE_LOG_ESCAPED '\\u%04x' "$___ARISE_LOG_CODE" || return
			___ARISE_LOG_S=${___ARISE_LOG_S//"$___ARISE_LOG_CH"/"$___ARISE_LOG_ESCAPED"}
		done
	fi
	___ARISE_ESCAPED=$___ARISE_LOG_S
}
___arise_emit() {
	local ___ARISE_LOG_SEQUENCE
	___ARISE_LOG_SEQUENCE=$(<"$___ARISE_SEQUENCE_FILE")
	printf '{"protocol":1,"id":"%s","sequence":%d,%s}\n' "$___ARISE_ID" "$___ARISE_LOG_SEQUENCE" "$1" >&3
	printf '%d\n' "$((___ARISE_LOG_SEQUENCE+1))" > "$___ARISE_SEQUENCE_FILE"
}
# Use the same decoder on normal completion and on a fatal global-scope exit.
___arise_emit_message() {
	___arise_escape_json "$2" || return
	if [[ $1 ]]; then
		___ARISE_ESCAPED=${___ARISE_ESCAPED//"$___ARISE_LOG_NUL"/\\u0000}
		___arise_emit '"kind":"elog","class":"'"$1"'","message":"'"$___ARISE_ESCAPED"'"'
	else
		___arise_emit '"kind":"log","stream":"stdout","message":"'"$___ARISE_ESCAPED"'"'
	fi
}
___arise_drain_log() {
	local __arise_line __arise_payload __arise_class='' __arise_pending=''
	while IFS= read -r __arise_line || [[ $__arise_line ]]; do
		if [[ $__arise_line == *"$___ARISE_LOG_MARKER"* ]]; then
			__arise_payload=${__arise_line#*"$___ARISE_LOG_MARKER"}
			if [[ $__arise_payload =~ ^(INFO|LOG|WARN|ERROR|QA)\| ]]; then
				__arise_class=${__arise_payload%%|*}
				__arise_line=${__arise_line%%"$___ARISE_LOG_MARKER"*}${__arise_payload#*|}
				if [[ $__arise_line == *"$___ARISE_LOG_MORE" ]]; then
					__arise_pending+=${__arise_line%"$___ARISE_LOG_MORE"}
					continue
				fi
			fi
		fi
		___arise_emit_message "$__arise_class" "$__arise_pending$__arise_line" || return
		__arise_pending=
		__arise_class=
	done
	[[ ! $__arise_class ]] || ___arise_emit_message "$__arise_class" "$__arise_pending"
}
# PMS 6, table 6.1. Keep the compatibility level local to this shell.
case $___ARISE_EAPI in
	7) ___ARISE_BASH_LEVEL=4.2 ;;
	8) ___ARISE_BASH_LEVEL=5.0 ;;
	9) ___ARISE_BASH_LEVEL=5.3 ;;
esac
readonly ___ARISE_BASH_LEVEL
# Stop before Bash parses the helper definitions. Bash 4.1 cannot
# parse the -v conditional used below, even in an uncalled function.
if (( BASH_VERSINFO[0] < ${___ARISE_BASH_LEVEL%.*} ||
	(BASH_VERSINFO[0] == ${___ARISE_BASH_LEVEL%.*} && BASH_VERSINFO[1] < ${___ARISE_BASH_LEVEL#*.}) )); then
	___arise_escape_json "EAPI $___ARISE_EAPI requires Bash $___ARISE_BASH_LEVEL or newer" || exit 1
	___arise_emit '"kind":"log","stream":"stdout","message":"'"$___ARISE_ESCAPED"'"'
	___ARISE_RESULT_EMITTED=1
	___arise_emit '"kind":"result","exit_code":126'
	exit 126
fi
# Ebuilds and eclasses call these helpers by name. Default phase functions
# are dispatched dynamically using EBUILD_PHASE_FUNC.
# shellcheck disable=SC2329
{
# Bash defers a trapped signal until the foreground command finishes.
# Notify the shell running the phase (or sourcing the ebuild) before
# ignored subshell statuses can let it execute another command.
___arise_abort_owner() {
	local __arise_owner=${___ARISE_COMMAND_OWNER-} __arise_pid=$BASHPID __arise_key __arise_parent
	[[ $__arise_owner =~ ^[1-9][0-9]*$ && $__arise_owner != "$__arise_pid" ]] || return 0
	# An external helper can be several processes below the phase (xargs,
	# make). Only signal a live ancestor, never an arbitrary inherited PID.
	# Direct external helpers also work when procfs is unavailable.
	while [[ $__arise_owner != "$PPID" && $__arise_pid != "$__arise_owner" ]]; do
		[[ $__arise_pid != 1 && -r /proc/$__arise_pid/status ]] || return 0
		__arise_parent=
		while IFS=$' \t:' read -r __arise_key __arise_parent; do
			[[ $__arise_key != PPid ]] || break
		done < "/proc/$__arise_pid/status"
		[[ $__arise_key == PPid && $__arise_parent =~ ^[1-9][0-9]*$ && $__arise_parent != "$__arise_pid" ]] || return 0
		__arise_pid=$__arise_parent
	done
	builtin kill -USR1 "$__arise_owner"
}
die() {
	local __arise_status=$?
	(( __arise_status )) || __arise_status=1
	if [ "${1-}" = -n ]; then
		shift
		if [[ ${PORTAGE_NONFATAL-} == 1 ]]; then
			printf '%s\n' "${*:-die called}" >&2
			return "$__arise_status"
		fi
	fi
	printf '%s\n' "${*:-die called}" >&2
	# A phase can discard the exit status of a subshell or command substitution.
	if [[ ${___ARISE_TRACK_DIE-} == 1 ]]; then
		[[ ! $___ARISE_DIE_FILE ]] || printf 'failed\n' > "$___ARISE_DIE_FILE"
		___arise_abort_owner
	fi
	exit 1
}
___arise_helper_failure() {
	local __arise_status=$?
	if [[ ${PORTAGE_NONFATAL-} == 1 ]]; then
		printf '%s failed (status %s)\n' "${FUNCNAME[1]}" "$__arise_status" >&2
		return "$__arise_status"
	fi
	die "${FUNCNAME[1]} failed (status $__arise_status)"
}
# Keep diagnostics out of command substitutions such as get_NINJAOPTS.
# PMS 12.3.5. Join arguments with spaces independently of the caller's IFS.
# echo -e and printf %b disagree on octal escapes without a leading zero.
___arise_elog() {
	local IFS=' ' __arise_end=$'\n' __arise_echo=-e
	if [[ $1 == -n ]]; then
		shift
		__arise_end=
		__arise_echo=-ne
	fi
	local __arise_class=$1 __arise_part __arise_prefix
	shift
	local __arise_text="$*"
	# A console or an explicit redirection must receive the actual bytes.
	if [[ ${___ARISE_CONSOLE_ACTIVE-} == 1 || ( -e /dev/fd/2 && ! /dev/fd/2 -ef $___ARISE_LOG_FILE ) ]]; then
		if [[ $__arise_text == *\\* ]]; then
			builtin echo "$__arise_echo" "$__arise_text" >&2
		else
			printf '%s%s' "$__arise_text" "$__arise_end" >&2
		fi
		return
	fi
	if [[ $__arise_text == *\\[0-9xuU]* ]]; then
		# Bash variables cannot contain NUL. Preserve it until JSON encoding.
		local __arise_expanded=
		while IFS= read -r -d '' __arise_part; do
			__arise_expanded+=$__arise_part$___ARISE_LOG_NUL
		done < <(builtin echo "$__arise_echo" "$__arise_text")
		__arise_text=$__arise_expanded$__arise_part
	else
		# Common escapes agree with echo -e. Stay in this shell and let
		# a \c stop printf before it writes the final newline.
		printf -v __arise_text '%b%s' "$__arise_text" "$__arise_end" || return
	fi
	[[ $__arise_text ]] || return 0
	__arise_prefix=$___ARISE_LOG_MARKER$__arise_class'|'
	# Keep one physical record per line, even for einfon or a trailing \c.
	if [[ $__arise_text == *$'\n' ]]; then
		__arise_text=${__arise_text%$'\n'}
	else
		__arise_text+=$___ARISE_LOG_MORE
	fi
	local __arise_next=$'\n'$__arise_prefix
	printf '%s%s\n' "$__arise_prefix" "${__arise_text//$'\n'/$__arise_next}" >&2
}
einfon() { ___arise_elog -n INFO "$@"; }
einfo() { ___arise_elog INFO "$@"; }
elog() { ___arise_elog LOG "$@"; }
ewarn() { ___arise_elog WARN "$@"; }
eerror() { ___arise_elog ERROR "$@"; }
eqawarn() { ___arise_elog QA "$@"; }
eqatag() {
	[[ ${1-} == -v ]] && shift
	local __arise_tag=${1-}; shift || :
	___arise_elog QA "${__arise_tag}${*:+: $*}"
}
contains_word() { has "$@"; }
find0() { find -files0-from - "$@"; }
___arise_add_sandbox_path() {
	local __arise_variable=${1-} __arise_path
	shift || return 2
	for __arise_path in "$@"; do
		[[ $__arise_path ]] || continue
		if [[ ${!__arise_variable-} ]]; then
			printf -v "$__arise_variable" '%s:%s' "${!__arise_variable}" "$__arise_path"
		else
			printf -v "$__arise_variable" '%s' "$__arise_path"
		fi
	done
	export "${__arise_variable?}" || return 125
}
addread() { ___arise_add_sandbox_path SANDBOX_READ "$@"; }
addwrite() { ___arise_add_sandbox_path SANDBOX_WRITE "$@"; }
adddeny() { ___arise_add_sandbox_path SANDBOX_DENY "$@"; }
addpredict() { ___arise_add_sandbox_path SANDBOX_PREDICT "$@"; }
___eapi_has_version_functions() { [[ ${1-${EAPI-0}} == [789] ]]; }
___eapi_has_strict_keepdir() { [[ ${1-${EAPI-0}} == [89] ]]; }
___makeopts_jobs() {
	local __arise_token __arise_jobs=1
	for __arise_token in ${MAKEOPTS-}; do
		[[ $__arise_token =~ ^-j([0-9]+)$ ]] && __arise_jobs=${BASH_REMATCH[1]}
	done
	printf '%s\n' "$__arise_jobs"
}
___parallel() (
	local __arise_max_procs __arise_retval=0 __arise_arg __arise_i=0 __arise_status
	__arise_max_procs=$(___makeopts_jobs)
	while IFS= read -r -d '' __arise_arg; do
		if (( __arise_i >= __arise_max_procs )); then
			wait -n; __arise_status=$?; (( __arise_i-- )); (( __arise_status == 0 )) || { __arise_retval=$__arise_status; break; }
		fi
		"$@" "$__arise_arg" & (( ++__arise_i ))
	done
	while (( __arise_i-- > 0 )); do wait -n || __arise_retval=$?; done
	return "$__arise_retval"
)
ebegin() { ___arise_elog INFO "$@" ...; }
eend() {
	local __arise_status=${1-}
	[[ $__arise_status =~ ^[0-9]+$ ]] || return 2
	shift
	if [[ $__arise_status != *[1-9]* ]]; then
		___arise_elog INFO ok
	elif (( $# )); then
		# A \c escape ends the message, never the status indicator.
		___arise_elog -n ERROR "$@"
		___arise_elog ERROR ' [failed]'
	else
		___arise_elog ERROR '[failed]'
	fi
	return "$__arise_status"
}
has() {
	local __arise_needle=${1-} __arise_candidate
	(( $# > 0 )) || return 1
	shift
	# Unlike [[ == ]], test compares literal arguments even under nocasematch.
	for __arise_candidate in "$@"; do
		[[ $__arise_candidate == "$__arise_needle" ]] && [ "$__arise_candidate" = "$__arise_needle" ] && return 0
	done
	return 1
}
# PMS 12.3.2. An ignored command-not-found status must not let a
# banned helper through. These three older helpers still work in EAPI 7.
einstall() { die "einstall is banned in EAPI $EAPI"; }
useq() {
	[[ $EAPI == 7 ]] || die "useq is banned in EAPI $EAPI"
	use "$@"
}
hasq() {
	[[ $EAPI == 7 ]] || die "hasq is banned in EAPI $EAPI"
	has "$@"
}
hasv() {
	[[ $EAPI == 7 ]] || die "hasv is banned in EAPI $EAPI"
	has "$@" || return 1
	printf '%s\n' "$1"
}
debug-print() { :; }
debug-print-function() { debug-print "${1-}: entering function" "${@:2}"; }
debug-print-section() { debug-print "now in section $*"; }
edo() {
	(( $# )) || { ___arise_helper_failure; return; }
	printf '%q ' "$@" >&2
	printf '\n' >&2
	"$@" || ___arise_helper_failure
}
use() {
	local __arise_flag=${1-} __arise_negate=0 __arise_enabled=1
	[[ $__arise_flag ]] || die "use: missing flag"
	[[ $__arise_flag == !* ]] && { __arise_negate=1; __arise_flag=${__arise_flag#!}; }
	[[ $__arise_flag && ${___ARISE_IUSE_DOMAIN[$__arise_flag]-} ]] || die "use: $__arise_flag is not in IUSE_EFFECTIVE"
	# Ebuilds can temporarily override USE. Compare the complete value
	# literally, even under nocasematch, before consulting the index.
	if [ "${USE-}" != "$___ARISE_INDEXED_USE" ]; then
		___arise_index_use
	fi
	[[ ${___ARISE_ENABLED_USE[$__arise_flag]-} ]] || __arise_enabled=0
	(( __arise_negate )) && __arise_enabled=$((1-__arise_enabled))
	(( __arise_enabled ))
}
___arise_index_use() {
	local __arise_flag
	local -a __arise_flags
	___ARISE_INDEXED_USE=${USE-}
	___ARISE_ENABLED_USE=()
	IFS=$' \t\n' read -r -a __arise_flags <<< "${___ARISE_INDEXED_USE//$'\n'/ }"
	for __arise_flag in "${__arise_flags[@]}"; do
		___ARISE_ENABLED_USE["$__arise_flag"]=1
	done
}
usex() {
	(( $# >= 1 && $# <= 5 )) || die "usex: invalid arguments"
	if use "$1"; then
		printf '%s%s\n' "${2-yes}" "${4-}"
	else
		printf '%s%s\n' "${3-no}" "${5-}"
	fi
}
# Capture the domain after all eclass contributions, before running phases.
___arise_index_iuse() {
	local __arise_flag
	local -a __arise_flags
	IFS=$' \t\n' read -r -a __arise_flags <<< "${IUSE//$'\n'/ } ${___ARISE_IMPLICIT_IUSE-}"
	for __arise_flag in "${__arise_flags[@]}"; do
		__arise_flag=${__arise_flag#[+-]}
		[[ ! $__arise_flag ]] || ___ARISE_IUSE_DOMAIN["$__arise_flag"]=1
	done
	# Seed once in the phase parent so command substitutions inherit it.
	___arise_index_use
}
in_iuse() {
	[[ ${1-} && ${___ARISE_IUSE_DOMAIN[$1]-} ]]
}
usev() {
	local __arise_max=2
	[[ $EAPI != 7 ]] || __arise_max=1
	(( $# <= __arise_max )) || die "usev takes at most $__arise_max arguments"
	use "$1" || return 1
	printf '%s\n' "${2-${1#!}}"
}
use_with() {
	(( $# >= 1 && $# <= 3 )) && [[ $# != 1 || $1 != !* ]] || die "use_with: invalid arguments"
	local __arise_name=${2:-$1}
	if use "$1"; then
		printf '%s\n' "--with-$__arise_name${3+=$3}"
	else
		printf '%s\n' "--without-$__arise_name"
	fi
}
use_enable() {
	(( $# >= 1 && $# <= 3 )) && [[ $# != 1 || $1 != !* ]] || die "use_enable: invalid arguments"
	local __arise_name=${2:-$1}
	if use "$1"; then
		printf '%s\n' "--enable-$__arise_name${3+=$3}"
	else
		printf '%s\n' "--disable-$__arise_name"
	fi
}
___arise_missing_nonfatal_command() { printf 'nonfatal requires a command\n' >&2; return 1; }
nonfatal() {
	# Even a successful argument-count test here would overwrite PIPESTATUS
	# before a wrapped assert can inspect it.
	PORTAGE_NONFATAL=1 "${1:-___arise_missing_nonfatal_command}" "${@:2}"
}
# Test literal options and snapshot keys with [ ] so an ebuild's
# nocasematch setting cannot change a domain or select another package.
# The caller owns the dynamically scoped domain.
___arise_query_domain() {
	if (( $# == 2 )); then
		[ "$1" = -b ] || [ "$1" = -d ] || [ "$1" = -r ] || return 2
		__arise_domain=${1#-}
		shift
	fi
	[[ $# == 1 && $1 && $1 != -* ]] || return 2
}
___arise_query_version() {
	# Keep an execution failure distinct from a valid negative answer.
	__arise_answer=$("$___ARISE_QUERY_HELPER" __phase-query "$1" "$__arise_domain" "$__arise_query" "${USE-}") && return 0
	case $? in
		126|127) die "cannot execute the Arise version query helper for $__arise_query. Check that the build user can execute the Arise binary." ;;
	esac
	return 2
}
has_version() {
	local __arise_domain=r
	___arise_query_domain "$@" || return 2
	(( $# == 1 )) || shift
	local __arise_query=${1-} __arise_line __arise_answer __arise_key
	__arise_key=${__arise_domain}$'\t'${__arise_query}
	while IFS= read -r __arise_line; do
		[ "${__arise_line%$'\t'*}" = "$__arise_key" ] || continue
		[[ ${__arise_line##*$'\t'} == 1 ]]
		return
	done <<< "${___ARISE_HAS_VERSION-}"
	# Legacy caller-provided snapshots used an unqualified query key.
	while IFS= read -r __arise_line; do
		[ "${__arise_line%%$'\t'*}" = "$__arise_query" ] || continue
		[[ ${__arise_line##*$'\t'} == 1 ]]
		return
	done <<< "${___ARISE_HAS_VERSION-}"
	if [[ ${___ARISE_QUERY_HELPER-} ]]; then
		___arise_query_version has-version || return 2
		case $__arise_answer in
			1) ___ARISE_HAS_VERSION+="${__arise_key}"$'\t1\n'; return 0 ;;
			0) ___ARISE_HAS_VERSION+="${__arise_key}"$'\t0\n'; return 1 ;;
			*) printf 'has_version helper returned invalid answer for %s\n' "$__arise_query" >&2; return 2 ;;
		esac
	fi
	printf 'has_version query was not preflighted: %s\n' "$__arise_query" >&2
	return 2
}
best_version() {
	local __arise_domain=r __arise_query __arise_line __arise_key __arise_answer
	___arise_query_domain "$@" || return 2
	(( $# == 1 )) || shift
	__arise_query=${1-}
	__arise_key=${__arise_domain}$'\t'${__arise_query}
	while IFS= read -r __arise_line; do
		[ "${__arise_line%$'\t'*}" = "$__arise_key" ] || continue
		printf '%s\n' "${__arise_line##*$'\t'}"
		return 0
	done <<< "${___ARISE_BEST_VERSION-}"
	if [[ ${___ARISE_QUERY_HELPER-} ]]; then
		___arise_query_version best-version || return 2
		___ARISE_BEST_VERSION+="${__arise_key}"$'\t'"${__arise_answer}"$'\n'
		printf '%s\n' "$__arise_answer"
		return 0
	fi
	return 0
}
__arise_ver_split() {
	local LC_ALL=C __ver_v=${1-} __ver_s __ver_c
	___ARISE_VER_COMPONENTS=()
	while [[ $__ver_v ]]; do
		__ver_s=${__ver_v%%[a-zA-Z0-9]*}
		__ver_v=${__ver_v:${#__ver_s}}
		[[ $__ver_v == [0-9]* ]] && __ver_c=${__ver_v%%[^0-9]*} || __ver_c=${__ver_v%%[^a-zA-Z]*}
		__ver_v=${__ver_v:${#__ver_c}}
		___ARISE_VER_COMPONENTS+=( "$__ver_s" "$__ver_c" )
	done
}
__arise_ver_range() {
	local __ver_range=${1-} __ver_max=${2-}
	[[ $__ver_range =~ ^[0-9]+(-[0-9]*)?$ ]] || return 2
	___ARISE_VER_START=${__ver_range%-*}
	[[ $__ver_range == *-* ]] && ___ARISE_VER_END=${__ver_range#*-} || ___ARISE_VER_END=$___ARISE_VER_START
	[[ $___ARISE_VER_END ]] || ___ARISE_VER_END=$__ver_max
	# Treat indices as decimal and cap them before doing arithmetic.
	local __ver_name __ver_index
	for __ver_name in ___ARISE_VER_START ___ARISE_VER_END; do
		__ver_index=${!__ver_name}
		__ver_index=${__ver_index#"${__ver_index%%[!0]*}"}
		__ver_index=${__ver_index:-0}
		if (( ${#__ver_index} > ${#__ver_max} )) || (( __ver_index > __ver_max )); then __ver_index=$((__ver_max+1)); fi
		printf -v "$__ver_name" '%s' "$__ver_index"
	done
	(( ___ARISE_VER_START > __ver_max )) && return 0
	(( ___ARISE_VER_START <= ___ARISE_VER_END )) || return 2
	(( ___ARISE_VER_END > __ver_max )) && ___ARISE_VER_END=$__ver_max
	return 0
}
ver_cut() {
	local __ver_range=${1-} __ver_v=${2-${PV-}} __ver_max __ver_start __ver_end IFS=
	[[ $__ver_range ]] || return 2
	__arise_ver_split "$__ver_v"
	__ver_max=$((${#___ARISE_VER_COMPONENTS[@]}/2))
	__arise_ver_range "$__ver_range" "$__ver_max" || return
	__ver_start=$___ARISE_VER_START __ver_end=$___ARISE_VER_END
	if [[ ! ${___ARISE_VER_COMPONENTS[1]-} ]] || (( __ver_start > __ver_max )); then printf '\n'; return 0; fi
	(( __ver_start > 0 )) && __ver_start=$((__ver_start*2-1))
	printf '%s\n' "${___ARISE_VER_COMPONENTS[*]:__ver_start:__ver_end*2-__ver_start}"
}
ver_rs() {
	local __ver_v __ver_start __ver_end __ver_i __ver_max IFS=
	if (( $# & 1 )); then __ver_v=${!#}; else __ver_v=${PV-}; fi
	(( $# >= 2 )) || return 2
	[[ $__ver_v ]] || { printf '\n'; return 0; }
	__arise_ver_split "$__ver_v"
	# Range indices refer to the input. Clearing a separator in one pair
	# does not remove its position from subsequent substitutions.
	local __ver_leading=${___ARISE_VER_COMPONENTS[0]}
	__ver_max=$((${#___ARISE_VER_COMPONENTS[@]}/2-1))
	while (( $# >= 2 )); do
		__arise_ver_range "$1" "$__ver_max" || return
		__ver_start=$___ARISE_VER_START __ver_end=$___ARISE_VER_END
		if (( __ver_start > __ver_max )); then shift 2; continue; fi
		for ((__ver_i=__ver_start*2; __ver_i<=__ver_end*2; __ver_i+=2)); do
			[[ $__ver_i -eq 0 && -z $__ver_leading ]] && continue
			___ARISE_VER_COMPONENTS[__ver_i]=$2
		done
		shift 2
	done
	printf '%s\n' "${___ARISE_VER_COMPONENTS[*]}"
}
# PMS 3.3. Keep decimal components as text, including numbers larger
# than a shell integer. The caller supplies LC_ALL=C for byte ordering.
___arise_compare_digits() {
	local __ver_a=$1 __ver_b=$2
	if [[ $3 == fraction && ( $__ver_a == 0* || $__ver_b == 0* ) ]]; then
		__ver_a=${__ver_a%"${__ver_a##*[!0]}"}
		__ver_b=${__ver_b%"${__ver_b##*[!0]}"}
	else
		__ver_a=${__ver_a#"${__ver_a%%[!0]*}"}
		__ver_b=${__ver_b#"${__ver_b%%[!0]*}"}
		if (( ${#__ver_a} != ${#__ver_b} )); then
			___arise_cmp=$(( ${#__ver_a} > ${#__ver_b} ? 1 : -1 ))
			return 0
		fi
	fi
	if [[ $__ver_a < $__ver_b ]]; then ___arise_cmp=-1
	elif [[ $__ver_a > $__ver_b ]]; then ___arise_cmp=1
	else ___arise_cmp=0
	fi
}

___arise_compare_versions() {
	local __ver_pattern='^([0-9]+(\.[0-9]+)*)([a-z]?)((_(alpha|beta|pre|rc|p)[0-9]*)*)(-r([0-9]+))?$'
	local -a __ver_a __ver_b
	local __ver_la __ver_lb __ver_sa __ver_sb __ver_ra __ver_rb __ver_i __ver_kind=integer __ver_ta __ver_tb __ver_na __ver_nb
	local -A __ver_order=([alpha]=0 [beta]=1 [pre]=2 [rc]=3 [none]=4 [p]=5)
	[[ $1 =~ $__ver_pattern ]] || return 2
	IFS=. read -r -a __ver_a <<< "${BASH_REMATCH[1]}"
	__ver_la=${BASH_REMATCH[3]} __ver_sa=${BASH_REMATCH[4]} __ver_ra=${BASH_REMATCH[8]}
	[[ $2 =~ $__ver_pattern ]] || return 2
	IFS=. read -r -a __ver_b <<< "${BASH_REMATCH[1]}"
	__ver_lb=${BASH_REMATCH[3]} __ver_sb=${BASH_REMATCH[4]} __ver_rb=${BASH_REMATCH[8]}
	for ((__ver_i=0; __ver_i<${#__ver_a[@]} && __ver_i<${#__ver_b[@]}; __ver_i++)); do
		___arise_compare_digits "${__ver_a[__ver_i]}" "${__ver_b[__ver_i]}" "$__ver_kind"
		(( ___arise_cmp == 0 )) || return 0
		__ver_kind=fraction
	done
	if (( ${#__ver_a[@]} != ${#__ver_b[@]} )); then
		___arise_cmp=$(( ${#__ver_a[@]} > ${#__ver_b[@]} ? 1 : -1 ))
		return 0
	fi
	if [[ $__ver_la != "$__ver_lb" ]]; then
		[[ $__ver_la < $__ver_lb ]] && ___arise_cmp=-1 || ___arise_cmp=1
		return 0
	fi
	while [[ $__ver_sa || $__ver_sb ]]; do
		__ver_ta=none __ver_tb=none __ver_na='' __ver_nb=''
		if [[ $__ver_sa =~ ^_([a-z]+)([0-9]*) ]]; then
			__ver_ta=${BASH_REMATCH[1]} __ver_na=${BASH_REMATCH[2]} __ver_sa=${__ver_sa#"${BASH_REMATCH[0]}"}
		fi
		if [[ $__ver_sb =~ ^_([a-z]+)([0-9]*) ]]; then
			__ver_tb=${BASH_REMATCH[1]} __ver_nb=${BASH_REMATCH[2]} __ver_sb=${__ver_sb#"${BASH_REMATCH[0]}"}
		fi
		if [[ $__ver_ta != "$__ver_tb" ]]; then
			___arise_cmp=$(( __ver_order[$__ver_ta] > __ver_order[$__ver_tb] ? 1 : -1 ))
			return 0
		fi
		___arise_compare_digits "$__ver_na" "$__ver_nb" integer
		(( ___arise_cmp == 0 )) || return 0
	done
	___arise_compare_digits "$__ver_ra" "$__ver_rb" integer
}

ver_test() {
	local LC_ALL=C ___arise_cmp
	(( $# == 2 )) && set -- "${PVR-}" "$@"
	(( $# == 3 )) || return 2
	___arise_compare_versions "$1" "$3" || return 2
	case $2 in
		-eq) (( ___arise_cmp == 0 )) ;;
		-ne) (( ___arise_cmp != 0 )) ;;
		-lt) (( ___arise_cmp < 0 )) ;;
		-le) (( ___arise_cmp <= 0 )) ;;
		-gt) (( ___arise_cmp > 0 )) ;;
		-ge) (( ___arise_cmp >= 0 )) ;;
		*) return 2 ;;
	esac
}
ver_replacing() {
	local IFS=$' \t\n' __ver_op=${1-} __ver_right=${2-} __ver_replacing
	[[ $__ver_op && $__ver_right && $# -eq 2 ]] || return 2
	for __ver_replacing in ${REPLACING_VERSIONS-}; do
		ver_test "$__ver_replacing" "$__ver_op" "$__ver_right" && return 0
	done
	return 1
}
pipestatus() {
	local -a __arise_statuses=("${PIPESTATUS[@]}")
	local IFS=' ' __arise_status __arise_result=0
	(( $# == 0 )) || { (( $# == 1 )) && [ "$1" = -v ]; } || die "usage: pipestatus [-v]"
	if (( $# )); then printf '%s\n' "${__arise_statuses[*]}"; fi
	for __arise_status in "${__arise_statuses[@]}"; do
		(( __arise_status == 0 )) || __arise_result=$__arise_status
	done
	return "$__arise_result"
}
assert() {
	local -a __arise_statuses=("${PIPESTATUS[@]}")
	local __arise_status
	[[ ${EAPI-0} != 9 ]] || die "'assert' banned in EAPI ${EAPI}"
	for __arise_status in "${__arise_statuses[@]}"; do
		if (( __arise_status != 0 )); then
			die "$@"
			return
		fi
	done
	return 0
}
# PMS algorithms 12.2 and 12.4 share the lookup. Set the caller's local
# only for an existing variable, including a variable with an empty value.
___arise_abi_libdir() {
	local __arise_libvar=LIBDIR_${ABI-}
	if [[ ${ABI+x} && $__arise_libvar != *[!A-Za-z0-9_]* && -v $__arise_libvar ]]; then
		__arise_libdir=${!__arise_libvar}
	fi
}
get_libdir() {
	local __arise_libdir=lib
	___arise_abi_libdir
	printf '%s\n' "$__arise_libdir"
}
___ARISE_DESTTREE=/usr
___ARISE_INSDESTTREE=/
___ARISE_EXEDESTTREE=/usr/bin
___ARISE_DOCDESTTREE=
declare -a ___ARISE_INSOPTIONS=(-m0644)
declare -a ___ARISE_EXEOPTIONS=(-m0755)
declare -a ___ARISE_DIROPTIONS=(-m0755)
declare -a ___ARISE_DOCOMPRESS=(/usr/share/doc /usr/share/info /usr/share/man)
declare -a ___ARISE_DOCOMPRESS_SKIP=()
declare -a ___ARISE_DOSTRIP=(/)
declare -a ___ARISE_DOSTRIP_SKIP=()
___arise_image_path() {
	local __arise_path=${1-} __arise_dir
	[[ ${ED-} && $__arise_path ]] || { printf 'image helper requires ED and a path\n' >&2; return 125; }
	[[ /$__arise_path/ != */../* ]] || { printf 'image helper destination escapes image: %s\n' "$__arise_path" >&2; return 125; }
	__arise_path=${ED%/}/${__arise_path#/}
	__arise_dir=$__arise_path
	[[ ${2-} != leaf ]] || __arise_dir=${__arise_path%/*}
	# Recheck at use, even when the phase already called insinto or exeinto.
	___arise_staged_directory "$__arise_dir" || { printf 'unsafe image directory: %s\n' "$__arise_dir" >&2; return 125; }
	printf '%s' "$__arise_path"
}
___arise_safe_name() { [[ ${1-} && $1 != */* && $1 != . && $1 != .. ]]; }
___arise_install_dir() { install -d "${___ARISE_DIROPTIONS[@]}" -- "$@"; }
___arise_ensure_destination() {
	(( $# == 1 )) || { printf '%s requires one destination\n' "${FUNCNAME[2]}"; return 1; }
	local __arise_destination
	__arise_destination=$(___arise_image_path "$1") || return
	[[ -d $__arise_destination ]] || install -d -- "$__arise_destination"
}
into() { ___arise_into "$@" || ___arise_helper_failure; }

___arise_into() {
	___arise_ensure_destination "$@" || return
	___ARISE_DESTTREE=/${1#/}
}
insinto() { ___arise_insinto "$@" || ___arise_helper_failure; }
___arise_insinto() {
	___arise_ensure_destination "$@" || return
	___ARISE_INSDESTTREE=/${1#/}
}
exeinto() { ___arise_exeinto "$@" || ___arise_helper_failure; }
___arise_exeinto() {
	___arise_ensure_destination "$@" || return
	___ARISE_EXEDESTTREE=/${1#/}
}
# Installation options are arrays in the worker. Give each argument a
# separate environment entry so the external programs never have to parse
# shell quoting or evaluate data supplied by an ebuild.
___arise_export_options() {
	local __arise_prefix=___ARISE_OPT_$1_ __arise_index=0 __arise_value
	shift
	for __arise_value in "$@"; do
		export "$__arise_prefix$__arise_index=$__arise_value" || return
		((++__arise_index))
	done
	unset -v "$__arise_prefix$__arise_index"
}
___arise_import_options() {
	local __arise_prefix=___ARISE_OPT_$1_ __arise_index=0 __arise_name
	___ARISE_OPTIONS=()
	while __arise_name=$__arise_prefix$__arise_index; [[ -v $__arise_name ]]; do
		___ARISE_OPTIONS+=("${!__arise_name}")
		((++__arise_index))
	done
}

# The command runs in a fresh process. Only the private copies of the
# package variables cross exec in EAPI 9 (PMS 11.1).
___arise_external_command() {
	local D=$___ARISE_CMD_D EPREFIX=$___ARISE_CMD_EPREFIX ___ARISE_LIBRARY_LINKS=''
	local EAPI=$___ARISE_CMD_EAPI ED=$___ARISE_CMD_ED T=$___ARISE_CMD_T
	local PF=$___ARISE_CMD_PF PN=$___ARISE_CMD_PN SLOT=$___ARISE_CMD_SLOT CATEGORY=$___ARISE_CMD_CATEGORY
	local ROOT=$___ARISE_CMD_ROOT EROOT=$___ARISE_CMD_EROOT EBUILD_PHASE=$___ARISE_CMD_PHASE
	local ___ARISE_TRACK_DIE=1
	local -a ___ARISE_OPTIONS
	___arise_import_options INS
	local -a ___ARISE_INSOPTIONS=("${___ARISE_OPTIONS[@]}")
	___arise_import_options EXE
	local -a ___ARISE_EXEOPTIONS=("${___ARISE_OPTIONS[@]}")
	___arise_import_options DIR
	local -a ___ARISE_DIROPTIONS=("${___ARISE_OPTIONS[@]}")
	(( $# )) || { die -n "${0##*/} requires a filename"; return 1; }
	if [[ ${0##*/} == new* && $1 == - && -t 0 ]]; then
		die -n "${0##*/} cannot read from a terminal"
		return 1
	fi
	"${0##*/}" "$@"
}

# PMS 12.3.1 and 12.3.8–9. Materialise only manager functions, before
# sourcing any package code. The same implementations serve direct calls,
# xargs and subprocesses, without depending on Portage being installed.
___arise_prepare_commands() {
	local name
	local -a install_commands=(
		dobin doconfd dodir dodoc doenvd doexe doheader doinfo doinitd doins
		dolib.a dolib.so doman dosbin dosym fowners fperms keepdir
		newbin newconfd newdoc newenvd newexe newheader newinitd newins
		newlib.a newlib.so newman newsbin
	)
	[[ $___ARISE_EAPI == 9 ]] || install_commands+=(domo)
	___ARISE_COMMAND_DIR=$(mktemp -d "${TMPDIR:-/tmp}/.arise-commands.XXXXXXXX") || return
	[[ $___ARISE_COMMAND_DIR != *:* ]] || { printf 'command directory contains a colon\n' >&2; return 1; }
	{
		declare -f ___arise_abort_owner die ___arise_helper_failure ___arise_import_options ___arise_external_command \
			___arise_staged_directory ___arise_doc_destination ___arise_install_library ___arise_library_link \
			___arise_image_path ___arise_safe_name ___arise_install_dir ___arise_install_data_file \
			___arise_install_data_tree ___arise_special_install ___arise_install_man \
			___arise_change_attributes ___arise_attribute_path ___arise_attribute_tree ___arise_resolve_owner ___arise_fowners ___arise_fperms \
			___arise_keepdir ___arise_abi_libdir get_libdir "${install_commands[@]}" || return
		for name in "${install_commands[@]}"; do
			[[ $name == do* || $name == new* ]] || continue
			[[ $name != dosbin ]] || continue
			declare -f "___arise_$name" || return
		done
		printf '%s\n' '___arise_external_command "$@"'
	} > "$___ARISE_COMMAND_DIR/.install" || return
	for name in "${install_commands[@]}"; do
		# Resolve the executable path in the child.
		# shellcheck disable=SC2016
		printf '%s\n' '#!/bin/bash' 'source "${0%/*}/.install"' > "$___ARISE_COMMAND_DIR/$name" || return
	done
	{
		printf '%s\n' '#!/bin/bash' '___ARISE_TRACK_DIE=1'
		declare -f ___arise_abort_owner die ___arise_helper_failure emake || return
		printf '%s\n' 'emake "$@"'
	} > "$___ARISE_COMMAND_DIR/emake" || return
	printf '%s\n' '#!/bin/bash' '(( $# )) || exit 1' 'export PORTAGE_NONFATAL=1' 'exec -- "$@"' > "$___ARISE_COMMAND_DIR/nonfatal" || return
	chmod 0700 "$___ARISE_COMMAND_DIR"/* || return
	[[ -x $___ARISE_COMMAND_DIR/emake ]] || { printf 'cannot execute commands in %s\n' "$___ARISE_COMMAND_DIR" >&2; return 1; }
	unset -f emake "${install_commands[@]}"
}

# As in Portage, an empty argument list resets previously supplied options.
insopts() { ___ARISE_INSOPTIONS=("$@"); ___arise_export_options INS "$@"; }
exeopts() { ___ARISE_EXEOPTIONS=("$@"); ___arise_export_options EXE "$@"; }
diropts() { ___ARISE_DIROPTIONS=("$@"); ___arise_export_options DIR "$@"; }
libopts() { die "libopts is banned for EAPI ${EAPI-unknown}"; }
dohtml() { die "dohtml is banned for EAPI ${EAPI-unknown}"; }
dosed() { die "dosed is banned for EAPI ${EAPI-unknown}"; }
dolib() { die "dolib is banned for EAPI ${EAPI-unknown}"; }
___arise_queue_paths() {
	local __arise_target=$1 __arise_mode=include __arise_path __arise_part __arise_clean
	shift
	[[ ${___ARISE_RUNNING_PHASE-} == src_install ]] || die "$__arise_target may only be used in src_install"
	[ "${1-}" != -x ] || { __arise_mode=exclude; shift; }
	for __arise_path in "$@"; do
		[[ $__arise_path ]] || die "$__arise_target requires a nonempty path"
		# Compare complete, ED-relative components, including an explicit /.
		__arise_clean=
		while [[ $__arise_path ]]; do
			__arise_part=${__arise_path%%/*}
			if [[ $__arise_path == */* ]]; then __arise_path=${__arise_path#*/}; else __arise_path=; fi
			case $__arise_part in
				''|.) continue ;;
				..) die "$__arise_target path escapes image" ;;
				*) __arise_clean+=/$__arise_part ;;
			esac
		done
		__arise_path=${__arise_clean:-/}
		case $__arise_target:$__arise_mode in
			docompress:include) ___ARISE_DOCOMPRESS+=("$__arise_path") ;;
			docompress:exclude) ___ARISE_DOCOMPRESS_SKIP+=("$__arise_path") ;;
			dostrip:include) ___ARISE_DOSTRIP+=("$__arise_path") ;;
			dostrip:exclude) ___ARISE_DOSTRIP_SKIP+=("$__arise_path") ;;
		esac
	done
}
docompress() { ___arise_queue_paths docompress "$@"; }
dostrip() { ___arise_queue_paths dostrip "$@"; }
# rust-bin links its package documentation directory into /opt before
# einstalldocs. Resolve only that one relative link. Pass the physical
# destination to the ordinary image checks, never the link itself.
___arise_doc_destination() {
	local __arise_base=/usr/share/doc __arise_link __arise_dir
	___ARISE_INSDESTTREE=$__arise_base/${PF:-package}
	__arise_dir=${ED%/}$___ARISE_INSDESTTREE
	if [[ -L $__arise_dir ]]; then
		___arise_staged_directory "${__arise_dir%/*}" || return 125
		IFS= read -r -d '' __arise_link < <(readlink -z -- "$__arise_dir") || return 125
		[[ $__arise_link != /* ]] || return 125
		while [[ $__arise_link == ../* && $__arise_base ]]; do
			__arise_base=${__arise_base%/*}
			__arise_link=${__arise_link#../}
		done
		___ARISE_INSDESTTREE=$__arise_base/$__arise_link
		__arise_dir=${ED%/}$___ARISE_INSDESTTREE
		___arise_staged_directory "$__arise_dir" && [[ -d $__arise_dir ]] || return 125
	fi
	___ARISE_INSDESTTREE+=${1:+/$1}
}
docinto() { ___arise_docinto "$@" || ___arise_helper_failure; }
___arise_docinto() {
	# Portage accepts a bare docinto as a reset (cyrus-sasl, dnsmasq).
	if (( $# == 0 )); then set -- /; fi
	(( $# == 1 )) && [[ $1 ]] || { printf 'docinto expects a nonempty path or no arguments to reset\n'; return 1; }
	local ___ARISE_INSDESTTREE
	___arise_doc_destination "${1#/}" || { printf 'unsafe documentation directory: %s\n' "$PF" >&2; return 125; }
	___arise_ensure_destination "$___ARISE_INSDESTTREE" || return
	___ARISE_DOCDESTTREE=${1#/}
}
dobin() { ___arise_dobin "$@" || ___arise_helper_failure; }

___arise_dobin() { ___arise_special_install "$___ARISE_DESTTREE/bin" 0755 '' "$@"; }
newbin() { ___arise_newbin "$@" || ___arise_helper_failure; }
___arise_newbin() {
	[[ $# == 2 ]] && ___arise_safe_name "$2" || return 1
	___arise_special_install "$___ARISE_DESTTREE/bin" 0755 "$2" "$1"
}
dosbin() { ___arise_special_install "$___ARISE_DESTTREE/sbin" 0755 '' "$@" || ___arise_helper_failure; }
newsbin() { ___arise_newsbin "$@" || ___arise_helper_failure; }
___arise_newsbin() {
	[[ $# == 2 ]] && ___arise_safe_name "$2" || return 1
	___arise_special_install "$___ARISE_DESTTREE/sbin" 0755 "$2" "$1"
}
doexe() { ___arise_doexe "$@" || ___arise_helper_failure; }
___arise_doexe() {
  (( $# > 0 )) || { printf 'doexe requires files\n'; return 1; }
  local source destination; destination=$(___arise_image_path "$___ARISE_EXEDESTTREE") || return
  [[ -d $destination ]] || install -d -m0755 -- "$destination" || return
  for source in "$@"; do install "${___ARISE_EXEOPTIONS[@]}" -T -- "$source" "$destination/${source##*/}" || return; done
}
newexe() { ___arise_newexe "$@" || ___arise_helper_failure; }
___arise_newexe() {
  [[ $# == 2 ]] || { printf 'newexe requires source and name\n'; return 1; }
  ___arise_safe_name "$2" || { printf 'newexe requires a safe name\n'; return 1; }
  local destination source=$1 temporary=''; destination=$(___arise_image_path "$___ARISE_EXEDESTTREE") || return
  [[ -d $destination ]] || install -d -m0755 -- "$destination" || return
  if [[ $source == - ]]; then
    temporary=$(mktemp "${T:-${TMPDIR:-/tmp}}/newexe-stdin.XXXXXXXX") || return
    cat > "$temporary" || { rm -f -- "$temporary"; return 1; }
    source=$temporary
  fi
  install "${___ARISE_EXEOPTIONS[@]}" -T -- "$source" "$destination/$2"
  local status=$?
  [[ -z $temporary ]] || rm -f -- "$temporary"
  return "$status"
}
___arise_source_eclass() {
	local ___arise_metadata_name ___arise_source_status ___arise_export
	local -a ___arise_exports=()
	local -a ___arise_metadata_keys=( IUSE REQUIRED_USE DEPEND BDEPEND RDEPEND PDEPEND IDEPEND )
	# PMS 10.2: eclass dependency keys accumulate; EAPI 8 adds these two.
	[[ $EAPI == 8 || $EAPI == 9 ]] && ___arise_metadata_keys+=( PROPERTIES RESTRICT )
	local -A ___arise_metadata_saved=()
	for ___arise_metadata_name in "${___arise_metadata_keys[@]}"; do
		[[ -v $___arise_metadata_name ]] && ___arise_metadata_saved[$___arise_metadata_name]=${!___arise_metadata_name}
		unset "$___arise_metadata_name"
	done
	# shellcheck source=/dev/null
	source "$1"
	___arise_source_status=$?
	# A phase may be defined after EXPORT_FUNCTIONS. Resolve it before
	# returning to the caller, keeping nested eclass exports separate.
	for ___arise_export in "${___arise_exports[@]}"; do
		declare -F "${___arise_name}_${___arise_export}" >/dev/null ||
			die "EXPORT_FUNCTIONS: ${___arise_name}_${___arise_export} is not defined"
		eval "$___arise_export() { ${___arise_name}_${___arise_export} \"\$@\"; }" ||
			die "EXPORT_FUNCTIONS: cannot define $___arise_export"
	done
	for ___arise_metadata_name in "${___arise_metadata_keys[@]}"; do
		if [[ ${!___arise_metadata_name-} ]]; then
			___ARISE_ECLASS_METADATA[$___arise_metadata_name]+=" ${!___arise_metadata_name}"
		fi
		if [[ ${___arise_metadata_saved[$___arise_metadata_name]+present} ]]; then
			printf -v "$___arise_metadata_name" '%s' "${___arise_metadata_saved[$___arise_metadata_name]}"
		else
			unset "$___arise_metadata_name"
		fi
	done
	return "$___arise_source_status"
}
inherit() {
	# Bash dynamic scope restores the outer eclass, including its absence.
	local ___arise_name ___arise_directory ___arise_path ECLASS
  (( $# )) || die "inherit requires an eclass name"
  for ___arise_name in "$@"; do
    [[ $___arise_name != default && $___arise_name =~ ^[A-Za-z_][A-Za-z0-9_.-]*$ ]] || die "unsafe eclass name $___arise_name"
    [[ ${___ARISE_INHERITING[$___arise_name]-} ]] && die "circular eclass inherit: $___arise_name"
    ___arise_path=
    while IFS= read -r ___arise_directory; do
      [[ -f $___arise_directory/$___arise_name.eclass ]] && { ___arise_path=$___arise_directory/$___arise_name.eclass; break; }
    done <<< "${___ARISE_ECLASS_DIRS-}"
    [[ $___arise_path ]] || die "inherited eclass $___arise_name not found"
    ___ARISE_INHERITING[$___arise_name]=1
    ECLASS=$___arise_name
    ___arise_source_eclass "$___arise_path" || die "could not source eclass $___arise_name"
    unset '___ARISE_INHERITING[$___arise_name]'
    # PMS 10.1: repeat the source, deduplicate only the metadata list.
    if [[ ! ${___ARISE_INHERITED[$___arise_name]-} ]]; then
      ___ARISE_INHERITED[$___arise_name]=1
      INHERITED+="${INHERITED:+ }${___arise_name}"
    fi
  done
}
EXPORT_FUNCTIONS() {
	local ___arise_phase ___arise_candidate
	[[ ${ECLASS-} && ${___arise_name-} == "$ECLASS" ]] || die "EXPORT_FUNCTIONS outside eclass"
	for ___arise_phase in "$@"; do
		for ___arise_candidate in "${___ARISE_PHASE_NAMES[@]}"; do
			if [[ $___arise_phase == "$___arise_candidate" ]]; then
				___arise_exports+=("$___arise_candidate")
				continue 2
			fi
		done
		die "EXPORT_FUNCTIONS: unknown phase $___arise_phase"
	done
}
eapply_user() { ___arise_eapply_user || ___arise_helper_failure; }
___arise_eapply_user() {
  local __arise_basename __arise_directory __arise_patch_file __arise_tagfile
  local -A __arise_patch_by=()
  [[ ${WORKDIR-} ]] || { printf 'eapply_user requires WORKDIR\n'; return 1; }
  T=${T:-$WORKDIR/.arise-tmp}
  mkdir -p "$T" || return
  __arise_tagfile=$T/.portage_user_patches_applied
  [[ -f $__arise_tagfile ]] && return 0
  # PMS 12.3.7 counts calls, including a nonfatal failure. A later
  # patch may fail after earlier patches have changed the source tree.
  [[ ! -e $__arise_tagfile && ! -L $__arise_tagfile ]] || return 1
  : > "$__arise_tagfile" || return
  while IFS= read -r __arise_directory; do
    [[ $__arise_directory ]] || continue
    [[ -e $__arise_directory || -L $__arise_directory ]] || continue
    [[ -d $__arise_directory && -r $__arise_directory && -x $__arise_directory ]] || { printf 'cannot read user patch directory: %s\n' "$__arise_directory"; return 1; }
    for __arise_patch_file in "$__arise_directory"/*.patch "$__arise_directory"/*.diff; do
      [[ -e $__arise_patch_file || -L $__arise_patch_file ]] || continue
      __arise_basename=${__arise_patch_file##*/}
      if [[ -s $__arise_patch_file && -f $__arise_patch_file ]]; then
        __arise_patch_by[$__arise_basename]=$__arise_patch_file
      else
        unset '__arise_patch_by[$__arise_basename]'
      fi
    done
  done <<< "${___ARISE_USER_PATCH_DIRS-}"
  if (( ${#__arise_patch_by[@]} )); then
    while IFS= read -r -d '' __arise_basename; do
      __arise_patch_file=${__arise_patch_by[$__arise_basename]}
      eapply -- "$__arise_patch_file" || return
    done < <(printf '%s\0' "${!__arise_patch_by[@]}" | LC_ALL=C sort -z)
  fi
  return 0
}
eapply() {
	local __arise_path __arise_patch_file __arise_status __arise_separator=0
	local -a __arise_options=() __arise_patches=()

	# With --, everything to its left belongs to patch, including option values.
	has -- "$@" && __arise_separator=1
	while (( $# )); do
		if [[ $1 == -- ]]; then
			shift
			break
		fi
		(( __arise_separator )) || [[ $1 == -* ]] || break
		__arise_options+=("$1")
		shift
	done
	(( $# )) || die "eapply: no patch operands"
	if (( ! __arise_separator )); then
		for __arise_path in "$@"; do
			[[ $__arise_path != -* ]] || die "eapply: options must precede patch operands"
		done
	fi

	for __arise_path in "$@"; do
		if [[ -d $__arise_path ]]; then
			[[ $__arise_path == /* ]] || __arise_path=./$__arise_path
			__arise_patches=()
			while IFS= read -r -d '' __arise_patch_file; do
				__arise_patches+=("$__arise_patch_file")
			done < <(find -H "$__arise_path" -maxdepth 1 -mindepth 1 ! -name '.*' -xtype f \( -name '*.patch' -o -name '*.diff' \) -print0 | LC_ALL=C sort -z)
			(( ${#__arise_patches[@]} )) || die "eapply: patch directory is empty: $__arise_path"
		else
			__arise_patches=("$__arise_path")
		fi
		for __arise_patch_file in "${__arise_patches[@]}"; do
			if [[ -f $__arise_patch_file ]] && patch -p1 -f -g0 --no-backup-if-mismatch "${__arise_options[@]}" < "$__arise_patch_file"; then
				continue
			else
				__arise_status=$?
			fi
			if [[ ${PORTAGE_NONFATAL-} == 1 ]]; then
				printf 'eapply: failed to apply %s\n' "$__arise_patch_file"
				return "$__arise_status"
			fi
			die "eapply: failed to apply $__arise_patch_file"
		done
	done
}
# Keep a corrupt stream from truncating a previous output or following an
# output symlink. The temporary and final file are in the same directory.
___arise_unpack_stream() {
	local __arise_output=$1 __arise_temporary __arise_status
	shift
	[[ $__arise_output && $__arise_output != . && $__arise_output != .. ]] || return 1
	__arise_temporary=$(mktemp ./.arise-unpack.XXXXXXXX) || return
	if "$@" > "$__arise_temporary" && mv -fT -- "$__arise_temporary" "$__arise_output"; then
		return 0
	else
		__arise_status=$?
	fi
	rm -f -- "$__arise_temporary"
	return "$__arise_status"
}

___arise_unpack_deb() {
	# Like .a, a .deb exposes its members. Leave data.tar.* for the ebuild.
	local __arise_version
	__arise_version=$(ar --version 2>/dev/null) || __arise_version=
	if [[ $__arise_version == *"GNU ar"* ]] || ! command -v deb2targz >/dev/null; then
		ar x "$1"
		return
	fi
	# deb2targz writes alongside its input. Keep DISTDIR read-only.
	(
		local __arise_scratch
		__arise_scratch=$(mktemp -d ./.arise-deb.XXXXXXXX) || exit 1
		trap 'rm -rf -- "$__arise_scratch"' EXIT
		ln -s -- "$1" "$__arise_scratch/input.deb" || exit 1
		(cd "$__arise_scratch" && deb2targz input.deb) || exit 1
		local -a __arise_archives=( "$__arise_scratch"/input.tar.* )
		(( ${#__arise_archives[@]} == 1 )) && [[ -f ${__arise_archives[0]} ]] || exit 1
		mv -fT -- "${__arise_archives[0]}" "data.tar.${__arise_archives[0]##*.}"
	)
}

___arise_unpack_modes() {
	# Fix directories before descending into them. Batch file updates and
	# never follow symlinks, including those pointing outside WORKDIR.
	local __arise_failed
	__arise_failed=$(find . -mindepth 1 ! -type l \( \
		-type d \( ! -perm -0755 -o -perm /0022 \) \
			! -exec chmod a+rx,u+w,go-w -- {} \; -print -quit \
		-o ! -type d \( ! -perm -0644 -o -perm /0022 \) \
			-exec chmod a+r,u+w,go-w -- {} + \
	\)) || return 1
	[[ ! $__arise_failed ]]
}

unpack() {
	local __arise_archive __arise_source __arise_basename __arise_output
	local -a __arise_extract
	(( $# )) || { die -n "unpack: missing archive"; return; }
	for __arise_archive in "$@"; do
		# Ignore unknown formats before looking for a distfile (PMS 12.3.15).
		__arise_basename=${__arise_archive##*/}
		__arise_output=${__arise_basename%.*}
		case ${__arise_basename,,} in
			*.tar.gz|*.tar.z|*.tgz) __arise_extract=(tar --no-same-owner -xzf) ;;
			*.tar.bz2|*.tar.bz|*.tbz2|*.tbz) __arise_extract=(tar --no-same-owner -xjf) ;;
			*.tar.xz|*.txz) __arise_extract=(tar --no-same-owner -xJf) ;;
			*.tar.lzma) __arise_extract=(tar --no-same-owner --lzma -xf) ;;
			*.tar.zst|*.tzst) __arise_extract=(tar --no-same-owner --zstd -xf) ;;
			*.tar) __arise_extract=(tar --no-same-owner -xf) ;;
			*.gz|*.z) __arise_extract=(___arise_unpack_stream "$__arise_output" gzip -dc --) ;;
			*.bz2|*.bz) __arise_extract=(___arise_unpack_stream "$__arise_output" bzip2 -dc --) ;;
			*.xz) __arise_extract=(___arise_unpack_stream "$__arise_output" xz -dc --) ;;
			*.lzma) __arise_extract=(___arise_unpack_stream "$__arise_output" xz -F lzma -dc --) ;;
			*.zip|*.jar) __arise_extract=(unzip -qo) ;;
			*.a) __arise_extract=(ar x) ;;
			*.deb) __arise_extract=(___arise_unpack_deb) ;;
			*.7z) [[ $EAPI == 7 ]] || continue; __arise_extract=(7z x -y) ;;
			*.rar) [[ $EAPI == 7 ]] || continue; __arise_extract=(unrar x -idq -o+) ;;
			*.lha|*.lzh) [[ $EAPI == 7 ]] || continue; __arise_extract=(lha xfq) ;;
			*) continue ;;
		esac
		case $__arise_archive in
			/*) __arise_source=$__arise_archive ;;
			*/*) __arise_source=$PWD/$__arise_archive ;;
			*)
				[[ ${DISTDIR-} ]] || { die -n "unpack: missing DISTDIR for $__arise_archive"; return; }
				__arise_source=${DISTDIR%/}/$__arise_archive ;;
		esac
		[[ -f $__arise_source ]] || { die -n "unpack: not a regular file: $__arise_source"; return; }
		"${__arise_extract[@]}" "$__arise_source" </dev/null || {
			die -n "unpack: could not extract $__arise_archive"
			return
		}
	done
	___arise_unpack_modes || die -n "unpack: could not adjust permissions in $PWD"
}
doins() { ___arise_doins "$@" || ___arise_helper_failure; }

___arise_install_data_file() {
	local source=$1 target=$2
	if [[ ! -L $source ]]; then
		install "${___ARISE_INSOPTIONS[@]}" -T -- "$source" "$target"
	elif [[ $___ARISE_LIBRARY_LINKS ]]; then
		___arise_library_link "$source" "$target"
	else
		cp -PT --remove-destination -- "$source" "$target"
	fi
}
___arise_install_data_tree() {
	local source=$1 target=$2 child
	[[ ! -L $target && -r $source && -x $source ]] || return 1
	___arise_install_dir "$target" || return
	for child in "$source"/*; do
		if [[ -d $child && ! -L $child ]]; then
			___arise_install_data_tree "$child" "$target/${child##*/}" || return
		else
			___arise_install_data_file "$child" "$target/${child##*/}" || return
		fi
	done
}
___arise_doins() (
	local recursive=0 source destination target name sourcedir targetdir installed=0
	[ "${1-}" = -r ] && { recursive=1; shift; }
	[[ $# -gt 0 ]] || return 1
	destination=$(___arise_image_path "$___ARISE_INSDESTTREE") || return
	[[ -d $destination ]] || ___arise_install_dir "$destination" || return
	# Scope glob settings to this invocation, including hidden and empty directories.
	unset GLOBIGNORE
	set +f
	shopt -s dotglob nullglob
	shopt -u failglob
	for source in "$@"; do
		while [[ $source == */ && $source != / ]]; do source=${source%/}; done
		name=${source##*/}
		[[ $name && $name != .. ]] || return 1
		target=$destination/$name
		if [[ -d $source && ! -L $source ]]; then
			if (( ! recursive )); then
				[[ ${___ARISE_COPY_DOCS-} != 1 ]] || return 1
				continue
			fi
			sourcedir=$(realpath -e -- "$source") || return
			targetdir=$(realpath -m -- "$target") || return
			[[ $targetdir != "$sourcedir" && $targetdir != "$sourcedir/"* ]] || return 1
			___arise_install_data_tree "$source" "$target" || return
		else
			___arise_install_data_file "$source" "$target" || return
		fi
		installed=1
	done
	(( installed ))
)
newins() { ___arise_newins preserve "$@" || ___arise_helper_failure; }
___arise_newins() {
  local links=$1
  shift
  [[ $# == 2 ]] || { printf 'newins requires source and name\n'; return 1; }
  ___arise_safe_name "$2" || { printf 'newins requires a safe name\n'; return 1; }
  local destination source=$1 temporary=''; destination=$(___arise_image_path "$___ARISE_INSDESTTREE") || return
  [[ -d $destination ]] || ___arise_install_dir "$destination" || return
  if [[ $source == - ]]; then
    temporary=$(mktemp "${T:-${TMPDIR:-/tmp}}/newins-stdin.XXXXXXXX") || return
    cat > "$temporary" || { rm -f -- "$temporary"; return 1; }
    source=$temporary
  fi
  if [[ $links == preserve ]]; then
    ___arise_install_data_file "$source" "$destination/$2"
  else
    install "${___ARISE_INSOPTIONS[@]}" -T -- "$source" "$destination/$2"
  fi
  local status=$?
  [[ -z $temporary ]] || rm -f -- "$temporary"
  return "$status"
}
___arise_special_install() {
  local destination=$1 mode=$2 rename=${3-} source target temporary=''
  shift 3
  (( $# > 0 )) || return 1
  target=$(___arise_image_path "$destination") || return
  [[ -d $target ]] || install -d -m0755 -- "$target" || return
  if [[ $rename ]]; then
    [[ $# == 1 ]] || return 1
    ___arise_safe_name "$rename" || return 1
    source=$1
    if [[ $source == - ]]; then
      temporary=$(mktemp "${T:-${TMPDIR:-/tmp}}/special-install-stdin.XXXXXXXX") || return
      cat > "$temporary" || { rm -f -- "$temporary"; return 1; }
      source=$temporary
    fi
    install -m "$mode" -T -- "$source" "$target/$rename"
    local status=$?
    [[ -z $temporary ]] || rm -f -- "$temporary"
    return "$status"
  fi
  for source in "$@"; do
    install -m "$mode" -T -- "$source" "$target/${source##*/}" || return
  done
}
doinitd() { ___arise_doinitd "$@" || ___arise_helper_failure; }

___arise_doinitd() {
	local ___ARISE_EXEDESTTREE=/etc/init.d
	if [[ $EAPI == 7 ]]; then ___arise_doexe "$@"
	else ___arise_special_install /etc/init.d 0755 '' "$@"; fi
}
newinitd() { ___arise_newinitd "$@" || ___arise_helper_failure; }
___arise_newinitd() {
	[[ $# == 2 ]] && ___arise_safe_name "$2" || return 1
	local ___ARISE_EXEDESTTREE=/etc/init.d
	if [[ $EAPI == 7 ]]; then ___arise_newexe "$@"
	else ___arise_special_install /etc/init.d 0755 "$2" "$1"; fi
}
doconfd() { ___arise_doconfd "$@" || ___arise_helper_failure; }
___arise_doconfd() { if [[ ${EAPI-} == [89] ]]; then ___arise_special_install /etc/conf.d 0644 '' "$@"; else local old=$___ARISE_INSDESTTREE; ___ARISE_INSDESTTREE=/etc/conf.d; doins "$@"; local status=$?; ___ARISE_INSDESTTREE=$old; return "$status"; fi; }
newconfd() { ___arise_newconfd "$@" || ___arise_helper_failure; }
___arise_newconfd() { [[ $# == 2 ]] || { printf 'newconfd requires source and name\n'; return 1; }; if [[ ${EAPI-} == [89] ]]; then ___arise_special_install /etc/conf.d 0644 "$2" "$1"; else local old=$___ARISE_INSDESTTREE; ___ARISE_INSDESTTREE=/etc/conf.d; ___arise_newins dereference "$@"; local status=$?; ___ARISE_INSDESTTREE=$old; return "$status"; fi; }
doenvd() { ___arise_doenvd "$@" || ___arise_helper_failure; }
___arise_doenvd() { if [[ ${EAPI-} == [89] ]]; then ___arise_special_install /etc/env.d 0644 '' "$@"; else local old=$___ARISE_INSDESTTREE; ___ARISE_INSDESTTREE=/etc/env.d; doins "$@"; local status=$?; ___ARISE_INSDESTTREE=$old; return "$status"; fi; }
newenvd() { ___arise_newenvd "$@" || ___arise_helper_failure; }
___arise_newenvd() { [[ $# == 2 ]] || { printf 'newenvd requires source and name\n'; return 1; }; if [[ ${EAPI-} == [89] ]]; then ___arise_special_install /etc/env.d 0644 "$2" "$1"; else local old=$___ARISE_INSDESTTREE; ___ARISE_INSDESTTREE=/etc/env.d; ___arise_newins dereference "$@"; local status=$?; ___ARISE_INSDESTTREE=$old; return "$status"; fi; }
dodir() { ___arise_dodir "$@" || ___arise_helper_failure; }
___arise_dodir() { local path destination; (( $# > 0 )) || { printf 'dodir requires paths\n'; return 1; }; for path in "$@"; do destination=$(___arise_image_path "$path") || return; install -d "${___ARISE_DIROPTIONS[@]}" -- "$destination" || return; done; }
keepdir() { ___arise_keepdir "$@" || ___arise_helper_failure; }
___arise_keepdir() {

	local path destination slot=${SLOT:-0}
	for path in "$@"; do
		dodir "$path" || return
		destination=$(___arise_image_path "$path") || return
		: >> "$destination/.keep_${CATEGORY:-category}_${PN:-package}-${slot%/*}" || return
	done
}
doheader() { ___arise_doheader "$@" || ___arise_helper_failure; }
___arise_doheader() { local old=$___ARISE_INSDESTTREE oldopts=("${___ARISE_INSOPTIONS[@]}") olddiropts=("${___ARISE_DIROPTIONS[@]}"); ___ARISE_INSDESTTREE=/usr/include; if [[ ${EAPI-} == [89] ]]; then ___ARISE_INSOPTIONS=(-m0644); ___ARISE_DIROPTIONS=(-m0755); fi; doins "$@"; local status=$?; ___ARISE_INSDESTTREE=$old; ___ARISE_INSOPTIONS=("${oldopts[@]}"); ___ARISE_DIROPTIONS=("${olddiropts[@]}"); return "$status"; }
newheader() { ___arise_newheader "$@" || ___arise_helper_failure; }
___arise_newheader() { [[ $# == 2 ]] || { printf 'newheader requires source and name\n'; return 1; }; local old=$___ARISE_INSDESTTREE oldopts=("${___ARISE_INSOPTIONS[@]}") olddiropts=("${___ARISE_DIROPTIONS[@]}"); ___ARISE_INSDESTTREE=/usr/include; if [[ ${EAPI-} == [89] ]]; then ___ARISE_INSOPTIONS=(-m0644); ___ARISE_DIROPTIONS=(-m0755); fi; ___arise_newins dereference "$@"; local status=$?; ___ARISE_INSDESTTREE=$old; ___ARISE_INSOPTIONS=("${oldopts[@]}"); ___ARISE_DIROPTIONS=("${olddiropts[@]}"); return "$status"; }
# Keep link chains intact, including links to libraries installed later.
___arise_library_link() {
	local link source dir
	link=$(readlink -- "$1") || return
	if [[ $link == /* ]]; then
		source=$(realpath -ms -- "$1") || return
		dir=$EPREFIX/${___ARISE_INSDESTTREE#/}
		if [[ ${link%/*} == "${source%/*}" ]]; then
			link=${link##*/}
		else
			[[ $link != "${D%/}/"* ]] || link=/${link#"${D%/}/"}
			link=$(realpath -ms --relative-to="$dir" -- "$link") || return
		fi
	fi
	ln -snfT -- "$link" "$2"
}
___arise_install_library() {
	local ___ARISE_LIBRARY_LINKS=1 ___ARISE_INSDESTTREE action=$2
	local -a ___ARISE_INSOPTIONS=("-m$1")
	shift 2
	___ARISE_INSDESTTREE=$___ARISE_DESTTREE/$(get_libdir) || return
	if [[ $action == new ]]; then
		___arise_newins preserve "$@"
	else
		___arise_doins "$@"
	fi
}
dolib.a() { ___arise_dolib.a "$@" || ___arise_helper_failure; }
___arise_dolib.a() { ___arise_install_library 0644 files "$@"; }
dolib.so() { ___arise_dolib.so "$@" || ___arise_helper_failure; }
___arise_dolib.so() { ___arise_install_library 0755 files "$@"; }
newlib.a() { ___arise_newlib.a "$@" || ___arise_helper_failure; }
___arise_newlib.a() { ___arise_install_library 0644 new "$@"; }
newlib.so() { ___arise_newlib.so "$@" || ___arise_helper_failure; }
___arise_newlib.so() { ___arise_install_library 0755 new "$@"; }
fperms() { ___arise_fperms "$@" || ___arise_helper_failure; }

___arise_fperms() { ___arise_change_attributes chmod "$@"; }
# Return the physical target in REPLY, preserving whitespace in file names.
___arise_attribute_path() {
	local root
	IFS= read -r -d '' root < <(realpath -ez -- "$ED") || return 1
	IFS= read -r -d '' REPLY < <(realpath -ez -- "$1") || return 1
	[[ $REPLY == "$root" || $REPLY == "$root"/* ]] || {
		printf 'attribute path leaves image: %s\n' "$1" >&2
		return 1
	}
}

# -H may dereference nested links for attributes without traversing them.
# -L walks linked directories even with -h. Inspect each physical subtree
# before following any more edges, and require a successful find terminator.
___arise_attribute_tree() {
	local directory link REPLY index=0
	local -a pending=("$1")
	local -A seen=()
	while (( index < ${#pending[@]} )); do
		directory=${pending[index++]}
		[[ ! ${seen[$directory]+yes} ]] || continue
		seen[$directory]=1
		while :; do
			IFS= read -r -d '' link || return 1
			[[ $link ]] || break
			if (( nofollow )) && [[ ! -d $link ]]; then continue; fi
			___arise_attribute_path "$link" || return 1
			if [[ $walk == L && -d $REPLY ]]; then pending+=("$REPLY"); fi
		done < <(find -P "$directory" -type l -print0 && printf '\0')
	done
}

___arise_change_attributes() {
	local reference='' nofollow=0 recursive=0 dereference=0 walk=P switches REPLY scan=0
	# External helpers run in their own shell. Keep -h distinct from -H.
	shopt -u nocasematch
	[[ $1 != chmod ]] || walk=H
	local command=$1 option_end=0 operand='' arg path
	local -a options=() paths=()
	shift
	for arg in "$@"; do
		if (( ! option_end )) && [[ $arg == -- ]]; then
			option_end=1
			continue
		fi
		if (( ! option_end )) && [[ $arg == -* ]]; then
			# A symbolic chmod mode may start with a minus, e.g. -x or -rw.
			if [[ $command != chmod || $operand || ! $arg =~ ^-[ugorwxXst,+=-]+$ ]]; then
				# Only pass switches that leave the operand and image paths in their roles.
				case $arg in
					--reference=*)
						[[ ! $reference && ! $operand ]] || return 1
						reference=$(___arise_image_path "${arg#*=}" leaf && printf .) || return
						reference=${reference%.}
						___arise_attribute_path "$reference" || return
						continue ;;
					--recursive) recursive=1 ;;
					--changes|--silent|--quiet|--verbose|--preserve-root|--no-preserve-root) ;;
					--no-dereference) nofollow=1 dereference=0 ;;
					--dereference) nofollow=0 dereference=1 ;;
					--from=*) [[ $command == chown ]] || return 1 ;;
					*)
						[[ $arg =~ ^-[RcfvhHLP]+$ ]] || { printf 'unsupported %s option: %s\n' "$command" "$arg" >&2; return 1; }
						[[ $arg != *R* ]] || recursive=1
						[[ $arg != *h* ]] || { nofollow=1; dereference=0; }
						switches=${arg//[!HLP]/}
						[[ ! $switches ]] || walk=${switches: -1} ;;
				esac
				options+=("$arg")
				continue
			fi
		fi
		if [[ ! $operand && ! $reference ]]; then
			[[ $arg ]] || return 1
			operand=$arg
		else
			path=$(___arise_image_path "$arg" leaf && printf .) || return
			paths+=("${path%.}")
		fi
	done
	(( ${#paths[@]} )) || return 1
	# Check every operand before changing any of them. Recursive physical
	# walks leave link targets alone. chown -RH dereferences by default.
	if [[ $walk == L ]] || (( dereference )) || [[ $command == chown && $nofollow == 0 ]]; then
		scan=1
	fi
	for path in "${paths[@]}"; do
		if (( ! recursive )); then
			if (( ! nofollow )) && [[ -L $path ]]; then ___arise_attribute_path "$path" || return; fi
			continue
		fi
		[[ $walk != P ]] || continue
		if [[ -L $path ]]; then
			if (( nofollow )) && [[ ! -d $path ]]; then continue; fi
			___arise_attribute_path "$path" || return
			path=$REPLY
		fi
		if (( scan )) && [[ -d $path ]]; then
			___arise_attribute_tree "$path" || return
		fi
	done
	if [[ $reference ]]; then
		"$command" "${options[@]}" --reference="$reference" -- "${paths[@]}"
	else
		if [[ $command == chown ]]; then
			operand=$(___arise_resolve_owner "$operand") || return
		fi
		"$command" "${options[@]}" -- "$operand" "${paths[@]}"
	fi
}
dosym() { ___arise_dosym "$@" || ___arise_helper_failure; }
___arise_dosym() {
	[[ ${ED-} ]] || { printf 'dosym requires ED\n'; return 1; }
	local relative='' target destination image_destination image_root parent
	if [ "${1-}" = -r ]; then
		[[ ${EAPI-0} == [89] ]] || { printf 'dosym -r requires EAPI 8 or newer\n'; return 1; }
		relative=1
		shift
	fi
	[[ $# == 2 ]] || { printf 'dosym requires target and destination\n'; return 1; }
	# Both destination forms are rooted at ED, independent of the ebuild cwd.
	target=$1 destination=/${2#/}
	[[ $target && $destination != */ ]] || { printf 'dosym requires a target and destination basename\n'; return 1; }
	if [[ $relative ]]; then
		[[ $target == /* ]] || { printf 'dosym -r requires an absolute target\n'; return 1; }
		target=$(realpath -ms --relative-to="${destination%/*}/" -- "$target") || return
	fi
	image_destination=$(___arise_image_path "$destination" leaf) || return
	image_root=$(realpath -m -- "$ED") || return
	parent=$(realpath -m -- "${image_destination%/*}") || return
	[[ $parent == "$image_root" || $parent == "$image_root"/* ]] || { printf 'dosym destination escapes image\n'; return 1; }
	[[ -d ${image_destination%/*} ]] || ___arise_install_dir "${image_destination%/*}" || return
	ln -snfT -- "$target" "$image_destination"
}
dohard() { die "dohard is banned for EAPI ${EAPI-unknown}"; }
fowners() { ___arise_fowners "$@" || ___arise_helper_failure; }

___arise_fowners() { ___arise_change_attributes chown "$@"; }
___arise_resolve_owner() {
	local owner=$1 root=${ROOT:-/} eroot=${EROOT:-${ROOT:-/}} user group='' uid gid primary ids
	if [[ ${EBUILD_PHASE-} == install ]]; then
		root=${SYSROOT:-$root}
		eroot=${ESYSROOT:-$root}
	fi
	if [[ ${root%/} == '' && ${eroot%/} == '' ]]; then printf '%s' "$owner"; return; fi
	user=${owner%%:*}
	[[ $owner != *:* ]] || group=${owner#*:}
	uid=$user
	if [[ $user && ! $user =~ ^[0-9]+$ ]]; then
		ids=$(awk -F: -v name="$user" '$1 == name {print $3, $4; exit}' "${eroot%/}/etc/passwd") || return
		read -r uid primary <<< "$ids"
		[[ $uid =~ ^[0-9]+$ ]] || { printf 'fowners: unknown user %s in %s\n' "$user" "$eroot" >&2; return 1; }
	fi
	if [[ $owner != *:* ]]; then printf '%s' "$uid"; return; fi
	gid=${group:-$primary}
	if [[ $group && ! $group =~ ^[0-9]+$ ]]; then
		gid=$(awk -F: -v name="$group" '$1 == name {print $3; exit}' "${eroot%/}/etc/group") || return
	fi
	[[ $gid =~ ^[0-9]+$ ]] || { printf 'fowners: unknown group for %s in %s\n' "$owner" "$eroot" >&2; return 1; }
	printf '%s:%s' "$uid" "$gid"
}
emake() {
  local -a makeopts=() extra=()
  # Lists may span several lines. Split whitespace without globbing or
  # evaluating shell syntax in the user's make arguments.
  if [[ ${MAKEOPTS-} ]]; then
    read -r -a makeopts <<< "${MAKEOPTS//$'\n'/ }" || { ___arise_helper_failure; return; }
  fi
  if [[ ${EXTRA_EMAKE-} ]]; then
    read -r -a extra <<< "${EXTRA_EMAKE//$'\n'/ }" || { ___arise_helper_failure; return; }
  fi
  # A command-line -j would detach GNU Make from the shared jobserver.
  # Keep explicit ebuild overrides, load limits and unrelated make options.
  if [[ ${___ARISE_SHARED_MAKE-} && ${MAKEOPTS-} == "$___ARISE_COMPILER_OPTS" ]]; then
    local -a filtered=()
    local i
    for ((i=0; i<${#makeopts[@]}; i++)); do
      case ${makeopts[i]} in
        --) filtered+=("${makeopts[@]:i}"); break ;;
        -j|--jobs)
          if [[ ${makeopts[i+1]-} =~ ^[0-9]+$ ]]; then ((++i)); fi ;;
        *) [[ ${makeopts[i]} =~ ^(-j|--jobs=)[0-9]+$ ]] || filtered+=("${makeopts[i]}") ;;
      esac
    done
    makeopts=("${filtered[@]}")
  fi
  "${MAKE-make}" "${makeopts[@]}" "${extra[@]}" "$@" || ___arise_helper_failure
}
# Ebuilds may supply options. The default phase calls econf without them.
# shellcheck disable=SC2120
econf() {
	___arise_econf "$@" || ___arise_helper_failure
}
# Keep option matching case-sensitive without changing the caller's shell
# options or BASH_REMATCH. Only econf itself handles die and nonfatal.
___arise_econf() (
	builtin shopt -u nocasematch || return
	local __arise_source=${ECONF_SOURCE:-.} __arise_prefix=${EPREFIX-}/usr __arise_argument __arise_exec_prefix
	local __arise_conf_prefix=$__arise_prefix __arise_libdir='' __arise_conf_help
	for __arise_argument in "$@"; do
		case $__arise_argument in
			--exec-prefix=*) __arise_exec_prefix=${__arise_argument#*=} ;;
			--prefix=*) __arise_conf_prefix=${__arise_argument#*=} ;;
		esac
	done
	local -a __arise_defaults=(
		"--prefix=$__arise_prefix"
		"--datadir=$__arise_prefix/share"
		"--mandir=$__arise_prefix/share/man"
		"--infodir=$__arise_prefix/share/info"
		"--sysconfdir=${EPREFIX-}/etc"
		"--localstatedir=${EPREFIX-}/var/lib"
	)
	# PMS 12.3.8 uses the actual ABI setting, without get_libdir's fallback.
	___arise_abi_libdir
	# Algorithm 12.2 adds this default even if the caller provides
	# --libdir. The caller's arguments follow all defaults below.
	if [[ $__arise_libdir ]]; then
		__arise_defaults+=("--libdir=${__arise_exec_prefix-$__arise_conf_prefix}/$__arise_libdir")
	fi
	__arise_conf_help=$("$__arise_source/configure" --help 2>/dev/null) || return
	# PMS 12.3.8: only with-, enable- and disable- options need a boundary.
	# Command substitution removes trailing newlines, so accept end of text.
	local __arise_boundary='([^A-Za-z0-9+_.-]|$)'
	[[ $__arise_conf_help =~ --disable-dependency-tracking$__arise_boundary ]] && __arise_defaults+=(--disable-dependency-tracking)
	[[ $__arise_conf_help =~ --disable-silent-rules$__arise_boundary ]] && __arise_defaults+=(--disable-silent-rules)
	[[ $__arise_conf_help == *--docdir* ]] && __arise_defaults+=("--docdir=${EPREFIX-}/usr/share/doc/${PF:-package}")
	[[ $__arise_conf_help == *--htmldir* ]] && __arise_defaults+=("--htmldir=${EPREFIX-}/usr/share/doc/${PF:-package}/html")
	[[ $__arise_conf_help =~ --with-sysroot$__arise_boundary ]] && __arise_defaults+=("--with-sysroot=${ESYSROOT:-/}")
	if [[ $EAPI != 7 ]]; then
		[[ $__arise_conf_help == *--datarootdir* ]] && __arise_defaults+=("--datarootdir=${EPREFIX-}/usr/share")
		if [[ $__arise_conf_help =~ --enable-shared$__arise_boundary && $__arise_conf_help =~ --enable-static$__arise_boundary ]]; then
			__arise_defaults+=(--disable-static)
		fi
	fi
	[[ ${CBUILD-} ]] && __arise_defaults+=("--build=$CBUILD")
	__arise_defaults+=("--host=${CHOST-}")
	[[ ${CTARGET-} ]] && __arise_defaults+=("--target=$CTARGET")
	"$__arise_source/configure" "${__arise_defaults[@]}" "$@"
)
dodoc() { ___arise_dodoc "$@" || ___arise_helper_failure; }

___arise_dodoc() {
	local ___ARISE_INSDESTTREE
	___arise_doc_destination "$___ARISE_DOCDESTTREE" || { printf 'unsafe documentation directory: %s\n' "$PF" >&2; return 125; }
	local ___ARISE_COPY_DOCS=1
	local -a ___ARISE_INSOPTIONS=(-m0644) ___ARISE_DIROPTIONS=(-m0755) options=()
	[ "${1-}" = -r ] && { options=(-r); shift; }
	[[ ${1-} == -- ]] && shift
	(( $# )) || return 1
	___arise_doins "${options[@]}" "$@"
}
newdoc() { ___arise_newdoc "$@" || ___arise_helper_failure; }
___arise_newdoc() {
  [[ $# == 2 ]] || { printf 'newdoc requires source and name\n'; return 1; }
  ___arise_safe_name "$2" || { printf 'newdoc requires a safe name\n'; return 1; }
  local ___ARISE_INSDESTTREE
  local -a ___ARISE_INSOPTIONS=(-m0644) ___ARISE_DIROPTIONS=(-m0755)
  ___arise_doc_destination "$___ARISE_DOCDESTTREE" || { printf 'unsafe documentation directory: %s\n' "$PF" >&2; return 125; }
  ___arise_newins dereference "$@"
}
doman() { ___arise_doman "$@" || ___arise_helper_failure; }

___arise_doman() {
	local language file installed=0
	for file in "$@"; do
		if [ "${file:0:6}" = -i18n= ]; then
			language=${file#-i18n=}
			[[ -z $language ]] || ___arise_safe_name "$language" || return 1
		else
			___arise_install_man "$file" "${file##*/}" "${language-}" "${language+x}" || return
			installed=1
		fi
	done
	(( installed ))
}
___arise_install_man() {
	local source=$1 name=$2 language=$3 explicit=$4 section suffix='' destination
	[[ $name != .keep_* ]] || return 0
	case $name in
		*.gz|*.bz2|*.Z) suffix=.${name##*.}; name=${name%.*} ;;
	esac
	section=${name##*.}
	[[ $section == [0-9n]* ]] || { printf 'doman cannot determine section for %s\n' "$name" >&2; return 1; }
	if [[ -z $explicit ]]; then
		language=''
		if [[ $name =~ ^(.+)\.([a-z][a-z](_[A-Z][A-Z])?)\.([^.]+)$ ]]; then
			language=${BASH_REMATCH[2]}
			name=${BASH_REMATCH[1]}.${BASH_REMATCH[4]}
		fi
	fi
	[[ -f $source ]] || { printf 'doman: missing file %s\n' "$source" >&2; return 1; }
	[[ -s $source ]] || return 0
	destination=$(___arise_image_path "/usr/share/man/${language:+$language/}man${section:0:1}") || return
	mkdir -p -- "$destination" && install -m0644 -T -- "$source" "$destination/$name$suffix"
}
newman() { ___arise_newman "$@" || ___arise_helper_failure; }
___arise_newman() (
	[[ $# == 2 ]] && ___arise_safe_name "$2" || return 1
	local source=$1
	if [[ $source == - ]]; then
		source=$(mktemp "${T:-${TMPDIR:-/tmp}}/newman.XXXXXXXX") || return
		trap 'rm -f -- "$source"' EXIT
		cat > "$source" || return
	fi
	___arise_install_man "$source" "$2" '' ''
)
doinfo() { ___arise_doinfo "$@" || ___arise_helper_failure; }
___arise_doinfo() { ___arise_special_install /usr/share/info 0644 '' "$@"; }
domo() {
	[[ ${EAPI-} != 9 ]] || die "domo is banned in EAPI 9"
	___arise_domo "$@" || ___arise_helper_failure
}
___arise_domo() {
  (( $# )) || return 1
  local source locale destination
  for source in "$@"; do
    [[ -f $source ]] || { printf 'domo source not found: %s\n' "$source"; return 1; }
    locale=${source##*/}; locale=${locale%.*}
    destination=$(___arise_image_path "/usr/share/locale/$locale/LC_MESSAGES") || return
    install -d -m0755 -- "$destination" || return
    install -m0644 -T -- "$source" "$destination/${MOPREFIX:-${PN:-messages}}.mo" || return
  done
}

# Bash 4.2 lacks the attribute expansion introduced in Bash 4.4.
___arise_is_array() {
	[[ $(declare -p "$1" 2>/dev/null) =~ ^declare\ -[[:alpha:]]*a ]]
}
einstalldocs() {
	local -x ___ARISE_DOCDESTTREE=''
	local __arise_candidate
	if ___arise_is_array DOCS; then
		(( ${#DOCS[@]} == 0 )) || dodoc -r "${DOCS[@]}" || return
	elif [[ ${DOCS-} ]]; then
		# Scalar DOCS and HTML_DOCS use shell word splitting and glob expansion.
		# shellcheck disable=SC2086
		dodoc -r $DOCS || return
	elif [[ ! ${DOCS+x} ]]; then
		for __arise_candidate in README* ChangeLog AUTHORS NEWS TODO CHANGES THANKS BUGS FAQ CREDITS CHANGELOG; do
			if [[ -f $__arise_candidate && -s $__arise_candidate ]]; then dodoc "$__arise_candidate" || return; fi
		done
	fi
	___ARISE_DOCDESTTREE=html
	if ___arise_is_array HTML_DOCS; then
		(( ${#HTML_DOCS[@]} == 0 )) || dodoc -r "${HTML_DOCS[@]}"
	elif [[ ${HTML_DOCS-} ]]; then
		# shellcheck disable=SC2086
		dodoc -r $HTML_DOCS
	fi
}
default_src_prepare() {
	# PMS 9.1.5, listings 9.2 and 9.3. EAPI 7 accepts patch options.
	local -a __arise_separator=()
	[[ $EAPI == 7 ]] || __arise_separator=( -- )
	if ___arise_is_array PATCHES; then
		[[ -z ${PATCHES[*]} ]] || eapply "${__arise_separator[@]}" "${PATCHES[@]}" || return
	elif [[ ${PATCHES-} ]]; then
		# Scalar PATCHES is subject to splitting and filename expansion.
		# shellcheck disable=SC2086
		eapply "${__arise_separator[@]}" $PATCHES || return
	fi
	eapply_user
}
# A is a whitespace-delimited distfile list.
# shellcheck disable=SC2086
default_src_unpack() { [[ -z ${A-} ]] || unpack $A; }
# shellcheck disable=SC2119
default_src_configure() { [[ ! -x ${ECONF_SOURCE:-.}/configure ]] || econf; }
default_src_compile() { [[ ! -f Makefile && ! -f GNUmakefile && ! -f makefile ]] || emake; }
default_src_test() {
	# GNU make returns 2 for both missing targets and broken prerequisites.
	# Only a missing target permits trying the next choice (PMS 9.1.8).
	local __arise_target __arise_diagnostic
	for __arise_target in check test; do
		if __arise_diagnostic=$(LC_ALL=C nonfatal emake "$__arise_target" -n 2>&1 >/dev/null); then
			emake "$__arise_target"
			return
		elif (( $? == 2 )); then
			# A recursive $(MAKE) can run even under -n. Its missing
			# target is followed by the parent's recipe error. Only
			# the final fatal diagnostic can justify a fallback.
			case ${__arise_diagnostic##*\*\*\* } in
				"No rule to make target '$__arise_target'."*|"No rule to make target \`$__arise_target'."*) continue ;;
			esac
		fi
		printf '%s\n' "$__arise_diagnostic" >&2
		die "cannot determine whether make $__arise_target is available"
	done
	return 0
}
default_src_install() {
  if [[ -f Makefile || -f GNUmakefile || -f makefile ]]; then
    [[ ${D-} ]] || { printf 'default src_install requires D\n'; return 1; }
    emake DESTDIR="$D" install || return
  fi
  einstalldocs
}
default_pkg_setup() { :; }
default_pkg_pretend() { :; }
default_pkg_preinst() { :; }
default_pkg_postinst() { :; }
default_pkg_prerm() { :; }
default_pkg_postrm() { :; }
default_pkg_nofetch() {
	[[ -n ${A-} ]] || return 0
	elog "Obtain the following files for ${PN} and place them in DISTDIR:"
	local -a __arise_files
	local __arise_file
	IFS=' ' read -r -a __arise_files <<< "$A" || return 1
	for __arise_file in "${__arise_files[@]}"; do
		elog "  $__arise_file"
	done
}
default() {
  local __arise_implementation=default_${EBUILD_PHASE_FUNC-}
  declare -F "$__arise_implementation" >/dev/null || { printf 'default phase unavailable: %s\n' "${EBUILD_PHASE-}"; return 1; }
  "$__arise_implementation" "$@"
}
}
# Resolve link text in the target namespace, never against the build host.
# Links outside the selection must keep working under their original names.
___arise_index_links() {
	local __arise_path __arise_relative __arise_target __arise_key
	while IFS= read -r -d '' __arise_path && IFS= read -r -d '' __arise_target; do
		__arise_relative=/${__arise_path#"${ED%/}"/}
		__arise_key=$__arise_target
		if [[ $__arise_key == /* ]]; then
			[[ $__arise_key == "${EPREFIX-}"/* ]] || continue
			__arise_key=${__arise_key#"${EPREFIX-}"}
		else
			__arise_key=${__arise_relative%/*}/$__arise_key
		fi
		if [[ $__arise_key == *//* || $__arise_key == */./* || $__arise_key == */../* ]]; then
			IFS= read -r -d '' __arise_key < <(realpath -zms -- "$__arise_key") || return 1
		fi
		__arise_targets[$__arise_relative]=$__arise_target
		__arise_keys[$__arise_relative]=$__arise_key
	done < <(find "${ED%/}" -type l -printf '%p\0%l\0')
	for __arise_relative in "${!__arise_keys[@]}"; do
		[[ ${__arise_links[$__arise_relative]-} ]] && continue
		__arise_key=$__arise_relative
		while [[ $__arise_key && ! ${__arise_protected[$__arise_key]-} ]]; do
			__arise_protected[$__arise_key]=1
			__arise_key=${__arise_keys[$__arise_key]-}
		done
	done
	return 0
}

___arise_compress_links() {
	local __arise_relative __arise_key __arise_path __arise_changed=1
	# Resolve chains in any traversal order. Cycles never match.
	while (( __arise_changed )); do
		__arise_changed=0
		for __arise_relative in "${!__arise_targets[@]}"; do
			__arise_key=${__arise_keys[$__arise_relative]}
			[[ ${__arise_compressed[$__arise_key]-} && ! ${__arise_compressed[$__arise_relative]-} ]] || continue
			__arise_path=${ED%/}$__arise_relative
			ln -sT -- "${__arise_targets[$__arise_relative]}$__arise_suffix" "$__arise_path$__arise_suffix" || return
			rm -- "$__arise_path" || return
			__arise_compressed[$__arise_relative]=1
			__arise_changed=1
		done
	done
	return 0
}
# Never resolve a staged directory symlink in the host namespace. In
# particular, find -P alone does not protect intermediate path components.
___arise_staged_directory() {
	local __arise_path=${1%/}
	[[ ${D-} == /* && $__arise_path/ == "${D%/}"/* && $__arise_path/ != */../* ]] || return 1
	while [[ $__arise_path != "${D%/}" ]]; do
		[[ ! -L $__arise_path ]] || return 1
		__arise_path=${__arise_path%/*}
	done
	[[ ! -L $__arise_path ]]
}

# Each included subtree needs only one walk, even if an ebuild requested
# both the directory and individual files in either order.
___arise_staging_roots() {
	local __arise_item __arise_parent
	local -A __arise_wanted=()
	for __arise_item in "$@"; do
		[[ $__arise_item == /* && $__arise_item/ != */../* ]] || return 1
		__arise_wanted[$__arise_item]=1
	done
	__arise_roots=()
	for __arise_item in "${!__arise_wanted[@]}"; do
		__arise_parent=$__arise_item
		while [[ $__arise_parent != / ]]; do
			__arise_parent=${__arise_parent%/*}
			[[ $__arise_parent ]] || __arise_parent=/
			[[ ! ${__arise_wanted[$__arise_parent]-} ]] || continue 2
		done
		__arise_parent=${ED%/}$__arise_item
		___arise_staged_directory "${__arise_parent%/*}" || continue
		[[ -L $__arise_parent || -e $__arise_parent ]] && __arise_roots+=("$__arise_parent")
	done
	return 0
}

___arise_excluded() {
	local __arise_name=$1 __arise_skip
	shift
	for __arise_skip in "$@"; do
		[[ $__arise_skip == / || $__arise_name == "$__arise_skip" || $__arise_name == "$__arise_skip"/* ]] && return 0
	done
	return 1
}

___arise_compress_files() {
	local __arise_relative __arise_path __arise_header __arise_compressor=${PORTAGE_COMPRESS:-gzip} __arise_suffix
	local -a __arise_compress_flags=() __arise_files=() __arise_roots=()
	local -A __arise_compressed=() __arise_links=() __arise_keys=() __arise_targets=() __arise_protected=()
	[[ ${PORTAGE_COMPRESS_FLAGS-} ]] && read -r -a __arise_compress_flags <<< "$PORTAGE_COMPRESS_FLAGS"
	case $__arise_compressor in
		gzip) __arise_suffix=.gz ;;
		bzip2) __arise_suffix=.bz2 ;;
		xz) __arise_suffix=.xz ;;
		zstd) __arise_suffix=.zst ;;
		*) printf 'unsupported PORTAGE_COMPRESS: %s\n' "$__arise_compressor"; return 1 ;;
	esac
	___arise_staging_roots "${___ARISE_DOCOMPRESS[@]}" || return
	for __arise_path in "${__arise_roots[@]}"; do
		while IFS= read -r -d '' __arise_path; do
			__arise_relative=/${__arise_path#"${ED%/}"/}
			___arise_excluded "$__arise_relative" "${___ARISE_DOCOMPRESS_SKIP[@]}" "/usr/share/doc/${PF:-package}/html" && continue
			case $__arise_path in *.gz|*.bz2|*.xz|*.zst) continue ;; esac
			if [[ -L $__arise_path ]]; then
				__arise_links[$__arise_relative]=1
				continue
			fi
			# A compressed file need not have its usual extension. All four
			# signatures can be distinguished before the first NUL.
			IFS= read -r -d '' -n 5 __arise_header < "$__arise_path" || continue
			case $__arise_header in
				$'\x1f\x8b'*|BZh[1-9]*|$'\xfd7zXZ'|$'\x28\xb5\x2f\xfd'*) continue ;;
				# Zstd streams may begin with a skippable frame
				# (little-endian magic 0x184D2A50 through 0x184D2A5F).
				[P-_]$'\x2a\x4d\x18'*) continue ;;
			esac
			__arise_files+=("$__arise_relative")
		done < <(find "$__arise_path" \( -type l -o -type f -links 1 -size +128c \) -print0)
	done
	(( ${#__arise_files[@]} )) || return 0
	___arise_index_links || return
	for __arise_relative in "${__arise_files[@]}"; do
		[[ ! ${__arise_protected[$__arise_relative]-} ]] || continue
		__arise_path=${ED%/}$__arise_relative
		if [[ -e $__arise_path$__arise_suffix || -L $__arise_path$__arise_suffix ]]; then
			printf 'docompress destination already exists: %s\n' "$__arise_relative$__arise_suffix" >&2
			return 1
		fi
		case $__arise_compressor in
			gzip) gzip -9nf "${__arise_compress_flags[@]}" -- "$__arise_path" || return ;;
			bzip2)
				# bzip2 rounds mtimes to whole seconds (PMS 13.3.2).
				bzip2 -9fk "${__arise_compress_flags[@]}" -- "$__arise_path" || return
				[[ -f $__arise_path$__arise_suffix && ! -L $__arise_path$__arise_suffix ]] || return 1
				touch -mr "$__arise_path" -- "$__arise_path$__arise_suffix" || return
				rm -- "$__arise_path" || return
				;;
			xz) xz -9f "${__arise_compress_flags[@]}" -- "$__arise_path" || return ;;
			zstd) zstd -q -19 -f --rm "${__arise_compress_flags[@]}" -- "$__arise_path" || return ;;
		esac
		[[ -e $__arise_path$__arise_suffix && ! -e $__arise_path ]] && __arise_compressed[$__arise_relative]=1
	done
	___arise_compress_links
}

___arise_strip_files() {
	local __arise_path __arise_relative __arise_header __arise_file_kind
	local -a __arise_roots=()
	___arise_staging_roots "${___ARISE_DOSTRIP[@]}" || return
	for __arise_path in "${__arise_roots[@]}"; do
		while IFS= read -r -d '' __arise_path; do
			__arise_relative=/${__arise_path#"${ED%/}"/}
			___arise_excluded "$__arise_relative" "${___ARISE_DOSTRIP_SKIP[@]}" && continue
			# Avoid starting file for every data file in a package. Check
			# ELF and regular ar magic only. Thin archives refer outside ED.
			IFS= read -r -d '' -n 4 __arise_header < "$__arise_path" || continue
			[[ $__arise_header == $'\x7fELF' || $__arise_header == '!<ar' ]] || continue
			__arise_file_kind=$(LC_ALL=C file -b -- "$__arise_path") || return
			case $__arise_file_kind in
				*"current ar archive"*)
					strip -g -- "$__arise_path" || return
					ranlib -- "$__arise_path" || return ;;
				*"SB executable"*|*"SB pie executable"*|*"SB shared object"*|*"SB relocatable"*)
					strip --strip-unneeded -- "$__arise_path" || return ;;
			esac
		done < <(find "$__arise_path" -type f -links 1 -print0)
	done
	return 0
}

___arise_finalize_install_image() (
	# Ebuild matching preferences must not fold distinct image paths.
	builtin shopt -u nocasematch || return
	local LC_ALL=C
	[[ ${ED-} ]] || return 0
	___arise_staged_directory "$ED" || { printf 'staging directory crosses a symlink: %s\n' "$ED"; return 1; }
	# Regenerate the canonical GNU Info index only on the installed system.
	if ___arise_staged_directory "${ED%/}/usr/share/info" && [[ -d ${ED%/}/usr/share/info ]]; then
		rm -f "${ED%/}"/usr/share/info/dir{,.info}{,.Z,.gz,.bz2,.lzma,.lz,.xz,.zst} || return
	fi
	# Hard-linked objects can have excluded names. Leave them intact.
	___arise_compress_files || return
	if [[ ${___ARISE_STRIP-0} == 1 ]]; then
		___arise_strip_files || return
	fi
	if [[ ${EAPI-} == [89] ]]; then
		find "$ED" -depth -mindepth 1 -type d -empty -delete || return
	fi
	return 0
)
___arise_run_install_qa_checks() (
	local __arise_check
	: "${PORTAGE_INST_UID:=0}" "${PORTAGE_INST_GID:=0}"
	: "${PORTAGE_TMPDIR:=${WORKDIR%/*}}" "${PORTAGE_PYTHON:=python3}"
	# Install QA scripts use these Portage logging helpers. Define them only
	# inside the QA subshell so they cannot enter the package environment.
	# Both names are called by the sourced QA scripts.
	# shellcheck disable=SC2329
	__quiet_mode() { [[ ${PORTAGE_QUIET:-0} -eq 1 ]]; }
	# shellcheck disable=SC2329
	__vecho() { __quiet_mode || echo "$@" >&2; }
	while IFS= read -r __arise_check; do
		[[ $__arise_check ]] || continue
		# Portage treats each QA check as an external script while passing the
		# package environment through. Keep its image edits and diagnostics,
		# but discard functions, options, variables, traps, and directory changes.
		if ! (
			# A fatal error ends this advisory script only. Its descendants
			# must neither interrupt the phase nor mark the next phase failed.
			trap 'exit 1' USR1
			local -x ___ARISE_COMMAND_OWNER=$BASHPID ___ARISE_DIE_FILE=
			# shellcheck source=/dev/null
			source "$__arise_check"
		); then
			eerror "Install QA check ${__arise_check##*/} failed to run"
		fi
	done <<< "${___ARISE_INSTALL_QA_CHECKS-}"
	return 0
)
___arise_persist_variable() {
	[[ ! ${___ARISE_UNSAVED_VARIABLES[$1]-} ]] || return 1
	case $1 in
		S|___ARISE_INHERITED|___ARISE_DOCOMPRESS|___ARISE_DOCOMPRESS_SKIP|___ARISE_DOSTRIP|___ARISE_DOSTRIP_SKIP) return 0 ;;
		___ARISE_DESTTREE|___ARISE_INSDESTTREE|___ARISE_EXEDESTTREE|___ARISE_DOCDESTTREE|___ARISE_INSOPTIONS|___ARISE_EXEOPTIONS|___ARISE_DIROPTIONS) return 0 ;;
		___ARISE_*|SANDBOX_*|LD_PRELOAD|BASHPID|EUID|UID|PPID|SHELLOPTS|FUNCNAME|GROUPS|PIPESTATUS|DIRSTACK|LINENO|RANDOM|SECONDS|SHLVL|_|PWD|OLDPWD) return 1 ;;
		BASH_COMPAT|BASH_ENV|BASH_REMATCH|BASH_TRAPSIG|BASH_XTRACEFD|COMP_CWORD|COMP_POINT|COMP_WORDS|CHILD_MAX|COMPREPLY|COMP_LINE|COMP_TYPE|COMP_KEY|COLUMNS|CDPATH|COPROC|EXECIGNORE|ENV|FUNCNEST|FIGNORE|FCEDIT|GLOBIGNORE|GLOBSORT|HISTTIMEFORMAT|HISTFILESIZE|HISTCONTROL|HISTIGNORE|HISTFILE|HISTSIZE|HOSTFILE|INSIDE_EMACS|IGNOREEOF|INPUTRC|LINES|MAILCHECK|MAILPATH|MAPFILE|MAIL|OPTARG|POSIXLY_CORRECT|PROMPT_COMMAND|PROMPT_DIRTRIM|PS0|PS1|PS2|PS3|READLINE_ARGUMENT|READLINE_POINT|READLINE_LINE|READLINE_MARK|REPLY|TIMEFORMAT|TMOUT|auto_resume|histchars) return 1 ;;
		# Portage excludes ambient session/tool configuration when saving state.
		# Keep USE_EXPAND with its member variables. Binary and removal
		# hooks resume without the original profile (PMS 9.1 and 11.1).
		BLOCK_SIZE|COLORTERM|DF_BLOCK_SIZE|DU_BLOCK_SIZE|LS_BLOCK_SIZE|LS_COLORS|QUOTING_STYLE|TABSIZE|TERM|TIME_STYLE|DISPLAY|EDITOR|LESS|LESSOPEN|LOGNAME|PAGER|TERMCAP|USER|ftp_proxy|http_proxy|https_proxy|no_proxy|XDG_VTNR|CVS_RSH|ECHANGELOG_USER|GPG_AGENT_INFO|SHELL_SETS_TITLE|STY|WINDOW|XAUTHORITY) return 1 ;;
		SSH_AUTH_SOCK|SSH_AGENT_PID|SSH_ASKPASS|SSH_ASKPASS_REQUIRE|SSH_TTY|SSH_CLIENT|SSH_CONNECTION|SSH_ORIGINAL_COMMAND|SSH_USER_AUTH) return 1 ;;
		XDG_CONFIG_HOME|XDG_CONFIG_DIRS|XDG_CURRENT_DESKTOP|XDG_DATA_HOME|XDG_DATA_DIRS|XDG_MENU_PREFIX|XDG_RUNTIME_DIR|XDG_SEAT_PATH|XDG_SESSION_ID|XDG_SESSION_TYPE|XDG_SESSION_CLASS|XDG_SESSION_DESKTOP|XDG_SESSION_PATH) return 1 ;;
		CCACHE_DIR|CCACHE_CONFIGPATH|CCACHE_REMOTE_STORAGE|CCACHE_PREFIX|CCACHE_PREFIX_CPP|CCACHE_TEMPDIR|CCACHE_LOGFILE|DISTCC_DIR|DISTCC_HOSTS|DISTCC_LOG|DISTCC_SSH) return 1 ;;
		ACCEPT_LICENSE|BUILD_PREFIX|DOC_SYMLINKS_DIR|EBUILD_FORCE_TEST|FAKEROOTKEY|NOCOLOR|NO_COLOR|PKGDIR|PKGUSE|PKG_LOGDIR|PKG_TMPDIR|PORTAGE_BASHRC_FILES|PORTAGE_COMPRESS|PORTAGE_COMPRESS_EXCLUDE_SUFFIXES|PORTAGE_DOHTML_UNWARNED_SKIPPED_EXTENSIONS|PORTAGE_DOHTML_UNWARNED_SKIPPED_FILES|PORTAGE_DOHTML_WARN_ON_SKIPPED_FILES|PORTAGE_QUIET|PORTAGE_SANDBOX_DENY|PORTAGE_SANDBOX_PREDICT|PORTAGE_SANDBOX_READ|PORTAGE_SANDBOX_WRITE|PORTAGE_SOCKS5_PROXY|PREROOTPATH|ROOTPATH|RPMDIR|COLS|EBUILD_MASTER_PID|ECLASS_DEPTH|ENDCOL|LAST_E_CMD|LAST_E_LEN|MISC_FUNCTIONS_ARGS|MOPREFIX|PORTAGE_BASHRCS_SOURCED|PORTAGE_COLOR_*|PORTAGE_NONFATAL|QA_INTERCEPTORS|RC_ENDCOL|XARGS|_RC_GET_KV_CACHE|INSTALL_MASK|PKG_INSTALL_MASK) return 1 ;;
		MERGE_TYPE|REPLACING_VERSIONS|REPLACED_BY_VERSION|CATEGORY|PN|PV|PR|P|PVR|PF|SLOT|EPREFIX|ROOT|EROOT|SYSROOT|ESYSROOT|BROOT|WORKDIR|D|ED|T|FILESDIR|DISTDIR|HOME|TMPDIR|TMP|TEMP|EBUILD_PHASE|EBUILD_PHASE_FUNC|PORTAGE_LOG_FILE|PORTAGE_BUILDDIR|PORTAGE_CONFIGROOT) return 1 ;;
	esac
	[[ $1 =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]
}
___arise_write_declaration() {
	local ___ARISE_DECLARATION_FLAGS=${1#declare -}
	___ARISE_DECLARATION_FLAGS=${___ARISE_DECLARATION_FLAGS%% *}
	# Portage retains package values but removes readonly when restoring state.
	___ARISE_DECLARATION_FLAGS=${___ARISE_DECLARATION_FLAGS//r/}
	printf 'declare -%s %s\n' "${___ARISE_DECLARATION_FLAGS:--}" "${1#declare -* }"
}
___arise_refresh_defined_phases() {
	# Keep full function names for the protocol and saved hook headers.
	# PMS 7.4 exposes short names or a single dash to the ebuild.
	___ARISE_DEFINED_FUNCTIONS=
	DEFINED_PHASES=
  for ___ARISE_METADATA_PHASE in "${___ARISE_PHASE_NAMES[@]}"; do
		declare -F "$___ARISE_METADATA_PHASE" >/dev/null || continue
		___ARISE_DEFINED_FUNCTIONS+="${___ARISE_DEFINED_FUNCTIONS:+ }${___ARISE_METADATA_PHASE}"
		DEFINED_PHASES+="${DEFINED_PHASES:+ }${___ARISE_METADATA_PHASE#*_}"
	done
	[[ $DEFINED_PHASES ]] || DEFINED_PHASES=-
}
# Older shells print literal newlines inside scalar or array declarations.
# Frame them individually in one producer. An empty final record marks
# success so an interrupted producer cannot publish a partial snapshot.
___arise_write_framed_variables() {
	local ___ARISE_NAME ___ARISE_RECORD
	while IFS= read -r -d '' ___ARISE_RECORD; do
		[[ $___ARISE_RECORD ]] || return 0
		___arise_write_declaration "${___ARISE_RECORD%$'\n'}" || return
	done < <(
		while IFS= read -r ___ARISE_NAME; do
			___arise_persist_variable "$___ARISE_NAME" || continue
			builtin declare -p "$___ARISE_NAME" || exit 1
			printf '\0' || exit 1
		done < <(compgen -v | /usr/bin/env LC_ALL=C PATH=/usr/bin:/bin sort -u)
		printf '\0'
	)
	return 1
}
___arise_write_phase_environment() {
	local ___ARISE_SAVE_NAME ___ARISE_SAVE_DECLARATION
	local -a ___ARISE_SAVE_FUNCTIONS=()
	___arise_refresh_defined_phases
	printf '# ARISE_PHASE_STATE_V3\n' || return
	printf '# ARISE_LIFECYCLE_PHASES' || return
	for ___ARISE_SAVE_NAME in $___ARISE_DEFINED_FUNCTIONS; do
		[[ $___ARISE_SAVE_NAME != pkg_* ]] || printf ' %s' "$___ARISE_SAVE_NAME" || return
	done
	printf '\n' || return
	for ___ARISE_SAVE_NAME in "${!___ARISE_INITIAL_VARIABLES[@]}"; do
		___arise_persist_variable "$___ARISE_SAVE_NAME" || continue
		declare -p "$___ARISE_SAVE_NAME" >/dev/null 2>&1 || printf 'unset -v %s\n' "$___ARISE_SAVE_NAME" || return
	done
	# Probe the active shell rather than inferring quoting from BASH_COMPAT.
	local ___ARISE_PROBE=$'a\nb'
	if [[ $(builtin declare -p ___ARISE_PROBE) == *$'\n'* ]]; then
		___arise_write_framed_variables || return
	else
		# One line per variable. Keep the fast bulk dump on newer Bash.
		while IFS= read -r ___ARISE_SAVE_DECLARATION; do
			___ARISE_SAVE_NAME=${___ARISE_SAVE_DECLARATION#declare }
			___ARISE_SAVE_NAME=${___ARISE_SAVE_NAME#* }
			___ARISE_SAVE_NAME=${___ARISE_SAVE_NAME%%=*}
			___arise_persist_variable "$___ARISE_SAVE_NAME" || continue
			___arise_write_declaration "$___ARISE_SAVE_DECLARATION" || return
		done < <(declare -p | /usr/bin/env LC_ALL=C PATH=/usr/bin:/bin sort)
	fi
	while IFS= read -r ___ARISE_SAVE_NAME; do
		case $___ARISE_SAVE_NAME in ___arise_*) continue ;; esac
		[[ ! ${___ARISE_WORKER_FUNCTIONS[$___ARISE_SAVE_NAME]-} ]] || continue
		___ARISE_SAVE_FUNCTIONS+=("$___ARISE_SAVE_NAME")
	done < <(compgen -A function | /usr/bin/env LC_ALL=C PATH=/usr/bin:/bin sort -u)
	(( ${#___ARISE_SAVE_FUNCTIONS[@]} == 0 )) || declare -f "${___ARISE_SAVE_FUNCTIONS[@]}" || return
	if (( ${#___ARISE_SAVE_FUNCTIONS[@]} )); then
		# Read attributes separately so declaration-like text inside a function's
		# here-documents is never rewritten. Plain -f would print its body again.
		while IFS= read -r ___ARISE_SAVE_DECLARATION; do
			[[ $___ARISE_SAVE_DECLARATION == 'declare -f '* || $___ARISE_SAVE_DECLARATION == 'declare -fr '* ]] && continue
			___ARISE_SAVE_NAME=${___ARISE_SAVE_DECLARATION#declare -* }
			[[ $___ARISE_SAVE_NAME != ___arise_* && ! ${___ARISE_WORKER_FUNCTIONS[$___ARISE_SAVE_NAME]-} ]] || continue
			___arise_write_declaration "$___ARISE_SAVE_DECLARATION" || return
		done < <(shopt -u extdebug; declare -F)
	fi
	return 0
}
___arise_load_legacy_helpers() {
	local ___ARISE_LEGACY_LINE ___ARISE_LEGACY_NAME ___ARISE_LEGACY_DECLARATION
	[[ $___ARISE_SNAPSHOT_INPUT ]] || return 0
	while IFS= read -r ___ARISE_LEGACY_LINE; do
		[[ $___ARISE_LEGACY_LINE != '# ARISE_PHASE_STATE_V3' ]] || return 0
		[[ $___ARISE_LEGACY_LINE == '# ARISE_PHASE_STATE_V2' ]] || continue
		# V2 helper state used unreserved names. Import only these known fields.
		for ___ARISE_LEGACY_NAME in ARISE_INHERITED ARISE_DOCOMPRESS ARISE_DOCOMPRESS_SKIP ARISE_DOSTRIP ARISE_DOSTRIP_SKIP DESTTREE INSDESTTREE EXEDESTTREE DOCDESTTREE INSOPTIONS EXEOPTIONS DIROPTIONS; do
			___ARISE_LEGACY_DECLARATION=$(declare -p "$___ARISE_LEGACY_NAME" 2>/dev/null) || continue
			___ARISE_LEGACY_DECLARATION=${___ARISE_LEGACY_DECLARATION/ ${___ARISE_LEGACY_NAME}=/ ___ARISE_${___ARISE_LEGACY_NAME#ARISE_}=}
			builtin eval "${___ARISE_LEGACY_DECLARATION/declare /declare -g }" || return
			unset -v "$___ARISE_LEGACY_NAME" || return
		done
		return 0
	done < "$___ARISE_SNAPSHOT_INPUT"
	return 0
}
___arise_source_package_state() {
	# Select the source path here, then source it at global scope below.
	# declare statements sourced inside a function would otherwise be local.
	local ___ARISE_MARKER_LINE ___ARISE_NORMALIZE_STATUS
	[[ $___ARISE_SNAPSHOT_INPUT ]] || return 0
	# The child sources this same input read-only. Its output goes to mktemp.
	# shellcheck disable=SC2094
	while IFS= read -r ___ARISE_MARKER_LINE; do
		if [[ $___ARISE_MARKER_LINE == '# ARISE_PHASE_STATE_V3' ]]; then
			IFS= read -r ___ARISE_MARKER_LINE || return 2
			[[ $___ARISE_MARKER_LINE == '# ARISE_LIFECYCLE_PHASES' || $___ARISE_MARKER_LINE == '# ARISE_LIFECYCLE_PHASES '* ]] || {
				printf 'phase environment: missing lifecycle metadata\n' >&2
				return 2
			}
			return 0
		fi
		[[ $___ARISE_MARKER_LINE == '# ARISE_PHASE_STATE_V2' ]] || continue
		___ARISE_NORMALIZED_SNAPSHOT=$(mktemp "${___ARISE_SAVED_T:-/tmp}/.arise-state.XXXXXXXX") || return
		# Bash parses legacy values and functions in a child shell. Emitting
		# V3 there removes readonly without rewriting quoted data or function
		# here-documents as text, and without changing the original snapshot.
		if (
			# shellcheck source=/dev/null
			source "$___ARISE_SNAPSHOT_INPUT" >>"$___ARISE_LOG_FILE" 2>&1 || exit $?
			___arise_load_legacy_helpers || exit $?
			___arise_write_phase_environment
		) > "$___ARISE_NORMALIZED_SNAPSHOT"; then
			return 0
		else
			___ARISE_NORMALIZE_STATUS=$?
		fi
		printf 'phase worker: legacy environment normalization failed: %s\n' "$___ARISE_SNAPSHOT_INPUT" >&2
		rm -f -- "$___ARISE_NORMALIZED_SNAPSHOT"
		___ARISE_NORMALIZED_SNAPSHOT=
		return "$___ARISE_NORMALIZE_STATUS"
	done < "$___ARISE_SNAPSHOT_INPUT"
	return 0
}
___arise_validate_source_directory() {
	local ___ARISE_RESOLVED_SOURCE ___ARISE_RESOLVED_WORK
	[[ ${S-} ]] || S=$___ARISE_SAVED_S
	if [[ ${S-} == "$___ARISE_SAVED_S" ]]; then
		# An explicit request can bind S separately from WORKDIR. A default
		# source below WORKDIR still needs checking after unpack replaces it.
		if [[ ! ${___ARISE_SAVED_WORKDIR-} || ! ${S-} || ( $S != "$___ARISE_SAVED_WORKDIR" && $S != "$___ARISE_SAVED_WORKDIR"/* ) ]]; then
			return 0
		fi
	fi
	if [[ ${S-} != /* || ! ${___ARISE_SAVED_WORKDIR-} ]]; then
		printf 'ebuild S escapes WORKDIR: %s\n' "${S-}"
		return 126
	fi
	___ARISE_RESOLVED_SOURCE=$(realpath -m -- "$S") || return
	___ARISE_RESOLVED_WORK=$(realpath -m -- "$___ARISE_SAVED_WORKDIR") || return
	if [[ $___ARISE_RESOLVED_SOURCE != "$___ARISE_RESOLVED_WORK" && $___ARISE_RESOLVED_SOURCE != "$___ARISE_RESOLVED_WORK"/* ]]; then
		printf 'ebuild S escapes WORKDIR: %s\n' "$S"
		return 126
	fi
}
declare -A ___ARISE_INITIAL_VARIABLES=() ___ARISE_WORKER_FUNCTIONS=() ___ARISE_UNSAVED_VARIABLES=()
# Discover the running Bash version's own variables in a clean interpreter.
# Prefix guessing would discard application variables such as BASH_COMPLETION_*.
___ARISE_CLEAN_BASH_VARIABLES=$(env -i "$BASH" --noprofile --norc -c 'compgen -v') || {
	printf 'phase worker: cannot identify Bash runtime variables\n' >&2
	exit 1
}
while IFS= read -r ___ARISE_NAME; do
	[[ $___ARISE_NAME == PATH || $___ARISE_NAME == SHELL ]] || ___ARISE_UNSAVED_VARIABLES[$___ARISE_NAME]=1
done <<< "$___ARISE_CLEAN_BASH_VARIABLES"
unset ___ARISE_CLEAN_BASH_VARIABLES
while IFS= read -r ___ARISE_NAME; do
	# Filter whole families of inherited settings here, before sourcing
	# package code. Applying wildcards when saving would also discard
	# package variables such as SSH_SUPPORTED_FORMATS (PMS 11.2).
	case $___ARISE_NAME in
		SSH_*|XDG_CONFIG_*|XDG_CURRENT_*|XDG_DATA_*|XDG_MENU_*|XDG_RUNTIME_*|XDG_SEAT_*|XDG_SESSION_*|CCACHE_*|DISTCC_*)
			___ARISE_UNSAVED_VARIABLES[$___ARISE_NAME]=1
			continue ;;
	esac
	___arise_persist_variable "$___ARISE_NAME" && ___ARISE_INITIAL_VARIABLES["$___ARISE_NAME"]=1
done < <(compgen -v)
# Drop unavailable helpers before recording the manager's functions.
# Earlier EAPIs can inherit backports that must survive a phase restart.
if [[ $___ARISE_EAPI != 9 ]]; then unset -f ver_replacing edo pipestatus; fi
while IFS= read -r ___ARISE_NAME; do
	___ARISE_WORKER_FUNCTIONS["$___ARISE_NAME"]=1
done < <(compgen -A function)
___ARISE_LOG_FILE=$(mktemp) || {
  printf 'phase worker: cannot create log file\n' >&2
  exit 1
}
# Distinguish worker records from similar text in package output.
readonly ___ARISE_LOG_MARKER=$'\036ARISE_ELOG|'${___ARISE_LOG_FILE##*/}'|'
readonly ___ARISE_LOG_MORE="${___ARISE_LOG_FILE##*/}|more"
readonly ___ARISE_LOG_NUL="${___ARISE_LOG_FILE##*/}|nul"
# A command substitution can swallow a fatal error while sourcing the
# ebuild, before any phase runs. Track failures for metadata queries too.
___ARISE_DIE_FILE=$(mktemp) || exit 1
___ARISE_TRACK_DIE=1
trap 'exit 1' USR1
___ARISE_COMMAND_OWNER=$BASHPID
if [[ $___ARISE_COMMAND == run_phase || $___ARISE_COMMAND == run_phases ]]; then
	___arise_prepare_commands || exit 1
fi
readonly ___ARISE_COMMAND_DIR
___ARISE_STATUS=0
___ARISE_DECLARED_S=
readonly ___ARISE_SNAPSHOT_INPUT=${___ARISE_ENVIRONMENT_OVERLAY:-${___ARISE_ENVIRONMENT:-}}
# A disabled option is a valid state, not an error.
if builtin shopt -q extglob; then
	readonly ___ARISE_SNAPSHOT_EXTGLOB=-s
else
	readonly ___ARISE_SNAPSHOT_EXTGLOB=-u
fi
unset -v ECLASS INHERITED DEFINED_PHASES
INHERITED=
export -n ___ARISE_IMPLICIT_IUSE ___ARISE_PROFILE_SHELL_NAMES
# A source package can have no distfiles. The list still exists.
A=${A-}
readonly ___ARISE_SAVED_A=$A
[[ $___ARISE_EAPI == 9 ]] || export A
readonly ___ARISE_SAVED_CATEGORY=${CATEGORY-} ___ARISE_SAVED_P=${P-} ___ARISE_SAVED_PF=${PF-} ___ARISE_SAVED_PN=${PN-}
readonly ___ARISE_SAVED_PV=${PV-} ___ARISE_SAVED_PR=${PR-} ___ARISE_SAVED_PVR=${PVR-} ___ARISE_SAVED_SLOT=${SLOT-}
readonly ___ARISE_SAVED_EPREFIX=${EPREFIX-} ___ARISE_SAVED_ROOT=${ROOT-} ___ARISE_SAVED_EROOT=${EROOT-} ___ARISE_SAVED_SYSROOT=${SYSROOT-} ___ARISE_SAVED_ESYSROOT=${ESYSROOT-} ___ARISE_SAVED_BROOT=${BROOT-}
readonly ___ARISE_SAVED_WORKDIR=${WORKDIR-} ___ARISE_SAVED_S=${S-} ___ARISE_SAVED_D=${D-} ___ARISE_SAVED_ED=${ED-} ___ARISE_SAVED_T=${T-}
# These belong to the current transaction, including when an older
# installed snapshot or a binary package has saved its build-time values.
export -n ___ARISE_MERGE_TYPE ___ARISE_REPLACING ___ARISE_REPLACED_BY
readonly ___ARISE_MERGE_TYPE=${___ARISE_MERGE_TYPE:-source}
readonly ___ARISE_REPLACING=${___ARISE_REPLACING-} ___ARISE_REPLACED_BY=${___ARISE_REPLACED_BY-}
readonly ___ARISE_SAVED_FILESDIR=${FILESDIR-} ___ARISE_SAVED_DISTDIR=${DISTDIR-} ___ARISE_SAVED_USE=${USE-}
readonly ___ARISE_SAVED_HOME=${HOME-} ___ARISE_SAVED_TMPDIR=${TMPDIR-} ___ARISE_SAVED_TMP=${TMP-} ___ARISE_SAVED_TEMP=${TEMP-}
readonly ___ARISE_SAVED_PATH=$PATH
declare -a ___ARISE_RUNTIME_VARIABLES=( FEATURES PORTAGE_FEATURES LC_MESSAGES LC_MONETARY LC_COLLATE LC_NUMERIC LC_CTYPE LC_PAPER LC_TIME LC_ALL LANG )
declare -A ___ARISE_SAVED_RUNTIME_SETTINGS=()
for ___ARISE_NAME in "${___ARISE_RUNTIME_VARIABLES[@]}"; do
	[[ ! -v $___ARISE_NAME ]] || ___ARISE_SAVED_RUNTIME_SETTINGS[$___ARISE_NAME]=${!___ARISE_NAME}
done
readonly ___ARISE_SAVED_BUILDDIR=${PORTAGE_BUILDDIR-} ___ARISE_SAVED_CONFIGROOT=${PORTAGE_CONFIGROOT-} ___ARISE_SAVED_LOG_FILE=${PORTAGE_LOG_FILE-}
declare -A ___ARISE_SAVED_SANDBOX_VALUES=() ___ARISE_SAVED_SANDBOX_EXPORTED=()
while IFS= read -r ___ARISE_NAME; do
  [[ $___ARISE_NAME == SANDBOX_* || $___ARISE_NAME == LD_PRELOAD ]] || continue
  ___ARISE_SAVED_SANDBOX_VALUES["$___ARISE_NAME"]=${!___ARISE_NAME-}
  [[ $(export -p 2>/dev/null) == *"declare -x $___ARISE_NAME="* || $(export -p 2>/dev/null) == *"declare -x $___ARISE_NAME" ]] &&
    ___ARISE_SAVED_SANDBOX_EXPORTED["$___ARISE_NAME"]=1
done < <(compgen -v)
___arise_restore_sandbox_environment() {
  local ___ARISE_CONTROL_NAME ___ARISE_CONTROL_DECLARATION ___ARISE_CONTROL_FLAGS
  while IFS= read -r ___ARISE_CONTROL_NAME; do
    [[ $___ARISE_CONTROL_NAME == SANDBOX_* || $___ARISE_CONTROL_NAME == LD_PRELOAD ]] || continue
	___ARISE_CONTROL_DECLARATION=$(declare -p "$___ARISE_CONTROL_NAME" 2>/dev/null) || continue
	___ARISE_CONTROL_FLAGS=${___ARISE_CONTROL_DECLARATION#declare -}
	___ARISE_CONTROL_FLAGS=${___ARISE_CONTROL_FLAGS%% *}
	if [[ $___ARISE_CONTROL_FLAGS == *r* ]]; then
		if [[ ! ${___ARISE_SAVED_SANDBOX_VALUES[$___ARISE_CONTROL_NAME]+present} || ${!___ARISE_CONTROL_NAME} != "${___ARISE_SAVED_SANDBOX_VALUES[$___ARISE_CONTROL_NAME]}" ]]; then
			printf 'ebuild changed readonly isolation control: %s\n' "$___ARISE_CONTROL_NAME"
			return 125
		fi
		continue
	fi
    unset "$___ARISE_CONTROL_NAME" 2>/dev/null || :
  done < <(compgen -v)
  for ___ARISE_CONTROL_NAME in "${!___ARISE_SAVED_SANDBOX_VALUES[@]}"; do
	___ARISE_CONTROL_DECLARATION=$(declare -p "$___ARISE_CONTROL_NAME" 2>/dev/null) || ___ARISE_CONTROL_DECLARATION=
	___ARISE_CONTROL_FLAGS=${___ARISE_CONTROL_DECLARATION#declare -}
	___ARISE_CONTROL_FLAGS=${___ARISE_CONTROL_FLAGS%% *}
	[[ $___ARISE_CONTROL_FLAGS != *r* ]] || continue
    printf -v "$___ARISE_CONTROL_NAME" '%s' "${___ARISE_SAVED_SANDBOX_VALUES[$___ARISE_CONTROL_NAME]}"
	if [[ ${___ARISE_SAVED_SANDBOX_EXPORTED[$___ARISE_CONTROL_NAME]-} ]]; then
		export "${___ARISE_CONTROL_NAME?}" || return 125
	fi
  done
	return 0
}
# PMS 5.3.2 and 11.1. EAPI 9 keeps profile control variables in the
# ebuild shell. Only value lists for implicit groups are special.
___arise_check_group_name() {
	[[ $1 =~ ^[a-zA-Z_][a-zA-Z0-9_]*$ ]] && return 0
	printf 'invalid USE_EXPAND group %q\n' "$1" >&2
	return 125
}
___arise_profile_visibility() {
	[[ $___ARISE_EAPI == 9 ]] || return 0
	local ___ARISE_GROUP ___ARISE_LIST
	local -a ___ARISE_GROUPS
	export -n ARCH CONFIG_PROTECT CONFIG_PROTECT_MASK USE_EXPAND USE_EXPAND_UNPREFIXED USE_EXPAND_HIDDEN USE_EXPAND_IMPLICIT IUSE_IMPLICIT ENV_UNSET || return 125
	___ARISE_LIST="${___ARISE_PROFILE_SHELL_NAMES-} ${USE_EXPAND-} ${USE_EXPAND_UNPREFIXED-}"
	IFS=$' \t\n' read -r -a ___ARISE_GROUPS <<< "${___ARISE_LIST//$'\n'/ }"
	for ___ARISE_GROUP in "${___ARISE_GROUPS[@]}"; do
		___arise_check_group_name "$___ARISE_GROUP" || return 125
		case $___ARISE_GROUP in SYSROOT|ESYSROOT|BROOT|HOME|TMPDIR) continue ;; esac
		export -n "${___ARISE_GROUP?}" || return 125
	done
	___ARISE_LIST=${USE_EXPAND_IMPLICIT-}
	IFS=$' \t\n' read -r -a ___ARISE_GROUPS <<< "${___ARISE_LIST//$'\n'/ }"
	for ___ARISE_GROUP in "${___ARISE_GROUPS[@]}"; do
		___arise_check_group_name "$___ARISE_GROUP" || return 125
		export -n "USE_EXPAND_VALUES_${___ARISE_GROUP}" || return 125
	done
	return 0
}
___arise_restore_managed_environment() {
	local ___ARISE_RUNTIME_NAME
	[[ -z $___ARISE_SAVED_CATEGORY ]] || CATEGORY=$___ARISE_SAVED_CATEGORY
	[[ -z $___ARISE_SAVED_P ]] || P=$___ARISE_SAVED_P
	[[ -z $___ARISE_SAVED_PF ]] || PF=$___ARISE_SAVED_PF
	[[ -z $___ARISE_SAVED_PN ]] || PN=$___ARISE_SAVED_PN
	[[ -z $___ARISE_SAVED_PV ]] || PV=$___ARISE_SAVED_PV
	[[ -z $___ARISE_SAVED_PR ]] || PR=$___ARISE_SAVED_PR
	[[ -z $___ARISE_SAVED_PVR ]] || PVR=$___ARISE_SAVED_PVR
	[[ $___ARISE_COMMAND == evaluate_metadata || ${___ARISE_CHECK_METADATA-} == 1 || -z $___ARISE_SAVED_SLOT ]] || SLOT=$___ARISE_SAVED_SLOT
  EPREFIX=$___ARISE_SAVED_EPREFIX ROOT=$___ARISE_SAVED_ROOT EROOT=$___ARISE_SAVED_EROOT SYSROOT=$___ARISE_SAVED_SYSROOT ESYSROOT=$___ARISE_SAVED_ESYSROOT BROOT=$___ARISE_SAVED_BROOT
  WORKDIR=$___ARISE_SAVED_WORKDIR S=$___ARISE_SAVED_S D=$___ARISE_SAVED_D ED=$___ARISE_SAVED_ED T=$___ARISE_SAVED_T
  FILESDIR=$___ARISE_SAVED_FILESDIR DISTDIR=$___ARISE_SAVED_DISTDIR USE=$___ARISE_SAVED_USE
  HOME=$___ARISE_SAVED_HOME TMPDIR=$___ARISE_SAVED_TMPDIR TMP=$___ARISE_SAVED_TMP TEMP=$___ARISE_SAVED_TEMP
  PORTAGE_BUILDDIR=$___ARISE_SAVED_BUILDDIR PORTAGE_CONFIGROOT=$___ARISE_SAVED_CONFIGROOT PORTAGE_LOG_FILE=$___ARISE_SAVED_LOG_FILE
  export HOME TMPDIR TMP TEMP PORTAGE_BUILDDIR PORTAGE_CONFIGROOT PORTAGE_LOG_FILE
	if [[ ${___ARISE_ENVIRONMENT-} && ! ${___ARISE_ENVIRONMENT_OVERLAY-} ]]; then
		PATH=$___ARISE_SAVED_PATH
		export PATH
		for ___ARISE_RUNTIME_NAME in "${___ARISE_RUNTIME_VARIABLES[@]}"; do
			if [[ ${___ARISE_SAVED_RUNTIME_SETTINGS[$___ARISE_RUNTIME_NAME]+present} ]]; then
				printf -v "$___ARISE_RUNTIME_NAME" '%s' "${___ARISE_SAVED_RUNTIME_SETTINGS[$___ARISE_RUNTIME_NAME]}" || return 125
				export "${___ARISE_RUNTIME_NAME?}" || return 125
			else
				unset -v "$___ARISE_RUNTIME_NAME" || return 125
			fi
		done
	fi
  if [[ $___ARISE_EAPI == 9 ]]; then
    export -n CATEGORY P PF PN PV PR PVR SLOT EPREFIX ROOT EROOT WORKDIR S D ED T FILESDIR DISTDIR USE 2>/dev/null || :
  else
    export CATEGORY P PF PN PV PR PVR SLOT EPREFIX ROOT EROOT WORKDIR S D ED T FILESDIR DISTDIR USE
  fi
	# A source phase can resume with a distfile list saved by an earlier
	# worker. The active request owns both the list and its visibility.
	if [[ ${___ARISE_ENVIRONMENT_OVERLAY-} ]]; then
		A=$___ARISE_SAVED_A || return 125
		[[ $___ARISE_EAPI == 9 ]] || export A || return 125
	fi
  export SYSROOT ESYSROOT BROOT
	# A saved environment can carry old export attributes and internal
	# IUSE variables from a different package manager (PMS 11.1.1).
	unset -v IUSE_EFFECTIVE IUSE_REFERENCEABLE ECLASS DESTTREE INSDESTTREE || return 125
	if [[ $___ARISE_EAPI == 9 ]]; then
		export -n INHERITED DEFINED_PHASES A || return 125
	fi
	___arise_profile_visibility
}
___arise_shell_compatibility() {
	# A foreign snapshot or a preceding phase can replace the value or
	# restore its export attribute independently.
	if [[ ${BASH_COMPAT-} != "$___ARISE_BASH_LEVEL" ]]; then
		BASH_COMPAT=$___ARISE_BASH_LEVEL || return 125
	fi
	builtin export -n BASH_COMPAT || return 125
}
___arise_shell_compatibility || ___ARISE_STATUS=$?
# Bash 5.2 introduced two defaults unaffected by BASH_COMPAT.
if (( BASH_VERSINFO[0] > 5 || (BASH_VERSINFO[0] == 5 && BASH_VERSINFO[1] >= 2) )); then
	builtin shopt -u globskipdots patsub_replacement
fi
if [[ $___ARISE_EAPI == 9 ]]; then
  export -n CATEGORY P PF PN PV PR PVR SLOT A FILESDIR DISTDIR WORKDIR S ROOT EROOT T EPREFIX D ED USE EBUILD_PHASE EBUILD_PHASE_FUNC MERGE_TYPE REPLACING_VERSIONS REPLACED_BY_VERSION ECLASS INHERITED DEFINED_PHASES 2>/dev/null || :
	___arise_profile_visibility >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
fi
if [[ $___ARISE_COMMAND == evaluate_metadata ]]; then
	unset SLOT
	EBUILD_PHASE=depend
	EBUILD_PHASE_FUNC=
	[[ $___ARISE_EAPI == 9 ]] || export EBUILD_PHASE EBUILD_PHASE_FUNC
elif [[ $___ARISE_COMMAND == run_phase || $___ARISE_COMMAND == run_phases ]]; then
	EBUILD_PHASE_FUNC=${___ARISE_PHASE:-${___ARISE_PHASES%%$'\n'*}}
	EBUILD_PHASE=${EBUILD_PHASE_FUNC#src_}
	EBUILD_PHASE=${EBUILD_PHASE#pkg_}
	if [[ $___ARISE_EAPI == 9 ]]; then
		export -n EBUILD_PHASE EBUILD_PHASE_FUNC
	else
		export EBUILD_PHASE EBUILD_PHASE_FUNC
	fi
fi
if (( ___ARISE_STATUS == 0 )); then
  # A saved environment is the phase's complete package state. Re-sourcing the
  # ebuild would resurrect unset variables/functions and overwrite phase changes.
	# declare -f can contain extended case patterns even when the original
	# function restored extglob after its definition. Enable it only for parsing
	# saved state, then restore the worker's option before executing any hook.
	builtin umask 022 || exit 1
	if [[ $___ARISE_SNAPSHOT_INPUT ]]; then
		builtin shopt -s extglob
	else
		builtin shopt -s failglob
	fi
	___ARISE_NORMALIZED_SNAPSHOT=
	if ___arise_source_package_state >>"$___ARISE_LOG_FILE" 2>&1; then
		# shellcheck source=/dev/null
		source "${___ARISE_NORMALIZED_SNAPSHOT:-${___ARISE_ENVIRONMENT_OVERLAY:-${___ARISE_ENVIRONMENT:-$___ARISE_EBUILD}}}" >>"$___ARISE_LOG_FILE" 2>&1
		___ARISE_STATUS=$?
		___arise_shell_compatibility || ___ARISE_STATUS=$?
		# PMS 11.1 excludes these settings from the initial environment.
		# A saved binary or installed environment bypasses the exec filter.
		# Preserve ordinary package exports across the phase sequence (11.2).
		if [[ ${___ARISE_ENVIRONMENT-} && ! ${___ARISE_ENVIRONMENT_OVERLAY-} ]]; then
			builtin unset -v GZIP BZIP BZIP2 CDPATH GREP_OPTIONS GREP_COLOR GLOBIGNORE || ___ARISE_STATUS=125
		fi
	else
		___ARISE_STATUS=$?
	fi
	[[ ! -s $___ARISE_DIE_FILE ]] || ___ARISE_STATUS=1
	[[ ! $___ARISE_NORMALIZED_SNAPSHOT ]] || rm -f -- "$___ARISE_NORMALIZED_SNAPSHOT"
	builtin shopt -u failglob
	# Bash can continue sourcing after an expansion error and return the
	# status of a later successful command. Check only the global-scope log.
	if [[ ! $___ARISE_SNAPSHOT_INPUT && $___ARISE_STATUS == 0 ]]; then
		while IFS= read -r ___ARISE_DIAGNOSTIC; do
			if [[ $___ARISE_DIAGNOSTIC != *"$___ARISE_LOG_MARKER"* && $___ARISE_DIAGNOSTIC =~ :\ line\ [0-9]+:\ no\ match:\  ]]; then
				___ARISE_STATUS=1
				break
			fi
		done < "$___ARISE_LOG_FILE"
	fi
	[[ ! $___ARISE_SNAPSHOT_INPUT ]] || builtin shopt "$___ARISE_SNAPSHOT_EXTGLOB" extglob || ___ARISE_STATUS=$?
	if (( ___ARISE_STATUS == 0 )); then
		___arise_load_legacy_helpers >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
	fi
  for ___ARISE_METADATA_NAME in "${!___ARISE_ECLASS_METADATA[@]}"; do
    printf -v "$___ARISE_METADATA_NAME" '%s%s' "${!___ARISE_METADATA_NAME-}" "${___ARISE_ECLASS_METADATA[$___ARISE_METADATA_NAME]}"
  done
  ___arise_restore_sandbox_environment >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
  if [[ ${___ARISE_ENVIRONMENT-} && ! ${___ARISE_ENVIRONMENT_OVERLAY-} ]]; then ___ARISE_DECLARED_S=$___ARISE_SAVED_S; else ___ARISE_DECLARED_S=${S-}; fi
fi
if (( ___ARISE_STATUS == 0 )); then
  ___arise_restore_managed_environment >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
	S=$___ARISE_DECLARED_S
	[[ $___ARISE_EAPI == 9 ]] || export S
	if [[ $___ARISE_COMMAND != evaluate_metadata ]]; then
		___arise_index_iuse
		___arise_validate_source_directory >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
	fi
fi
___ARISE_RESULT_CLASS=
if (( ___ARISE_STATUS == 0 )) && [[ ${EAPI-} != "$___ARISE_EAPI" ]]; then
  ___ARISE_RESULT_CLASS='"class":"eapi-mismatch",'
  printf 'ebuild EAPI %s does not match preflight EAPI %s\n' "${EAPI-<unset>}" "$___ARISE_EAPI" >>"$___ARISE_LOG_FILE"
  ___ARISE_STATUS=126
fi
# The final expression may depend on sourced eclasses or a saved snapshot.
# Ask the parent to evaluate it with the same parser as the resolver. This
# private request precedes dispatch and does not consume an event sequence.
___arise_check_required_use() {
	local ___arise_expression ___arise_answer ___arise_iuse
	___arise_escape_json "${REQUIRED_USE-}" || return 1
	___arise_expression=$___ARISE_ESCAPED
	___arise_escape_json "${IUSE-}" || return 1
	___arise_iuse=$___ARISE_ESCAPED
	___arise_escape_json "$1" || return 1
	printf '{"required_use":"%s","iuse":"%s","restrict":"%s"}\n' "$___arise_expression" "$___arise_iuse" "$___ARISE_ESCAPED" >&3 || return 1
	IFS= builtin read -r -u "$___ARISE_DECISION_FD" ___arise_answer || return 1
	case $___arise_answer in
		allow) ;;
		allow-restrict-strip) [[ $1 ]] || return 1; ___ARISE_RESTRICT_STRIP=1 ;;
		*) return 1 ;;
	esac
}
___arise_emit_metadata() {
	# A foreign snapshot may have INHERITED but no private worker array.
	# Preserve that list. Only older Arise snapshots need reconstruction.
	if [[ ! ${INHERITED-} ]] && (( ${#___ARISE_INHERITED[@]} )); then
		local IFS=' '
		INHERITED=${!___ARISE_INHERITED[*]}
	fi
  ___arise_refresh_defined_phases
  ___ARISE_METADATA_KEYS=( DEPEND RDEPEND BDEPEND IDEPEND PDEPEND IUSE REQUIRED_USE LICENSE PROPERTIES RESTRICT DEFINED_PHASES INHERITED KEYWORDS DESCRIPTION HOMEPAGE SRC_URI )
  if [[ $___ARISE_COMMAND == evaluate_metadata || ${___ARISE_CHECK_METADATA-} == 1 ]]; then
    ___ARISE_METADATA_KEYS+=( EAPI SLOT )
  fi
  for ___ARISE_METADATA_NAME in "${___ARISE_METADATA_KEYS[@]}"; do
    ___ARISE_METADATA_VALUE=${!___ARISE_METADATA_NAME-}
    [[ $___ARISE_METADATA_NAME != DEFINED_PHASES ]] || ___ARISE_METADATA_VALUE=$___ARISE_DEFINED_FUNCTIONS
    ___arise_escape_json "$___ARISE_METADATA_VALUE" || exit 1
    ___arise_emit '"kind":"metadata","class":"'"$___ARISE_METADATA_NAME"'","message":"'"$___ARISE_ESCAPED"'"'
  done
}
if (( ___ARISE_STATUS == 0 )) && [[ ${___ARISE_EMIT_METADATA-} == 1 || $___ARISE_COMMAND == evaluate_metadata ]]; then
  ___arise_emit_metadata
fi
if (( ___ARISE_STATUS == 0 )) && [[ $___ARISE_COMMAND == run_phase || $___ARISE_COMMAND == run_phases ]]; then
	# RESTRICT may come from an eclass or a saved environment. Use the
	# manager's conditional evaluator, including negative and nested flags.
	___ARISE_CHECK_RESTRICT=
	if [[ ${___ARISE_STRIP-} == 1 && ${RESTRICT-} == *strip* && ${___ARISE_PHASE-}${___ARISE_PHASES-} == *src_install* ]]; then
		___ARISE_CHECK_RESTRICT=$RESTRICT
	fi
	if [[ ${REQUIRED_USE-} || $___ARISE_CHECK_RESTRICT || ${___ARISE_CHECK_METADATA-} == 1 ]] && ! ___arise_check_required_use "$___ARISE_CHECK_RESTRICT"; then
		printf 'Source metadata, RESTRICT or REQUIRED_USE check failed before phase execution\n' >>"$___ARISE_LOG_FILE"
		___ARISE_STATUS=1
	fi
	[[ ${___ARISE_RESTRICT_STRIP-} != 1 ]] || ___ARISE_DOSTRIP=()
fi
exec {___ARISE_DECISION_FD}<&- || exit 1
___arise_run_one_phase() {
	builtin umask 022 || return
  local ___ARISE_RUNNING_PHASE=$1 ___ARISE_PHASE_DIRECTORY ___ARISE_OLD_DIRECTORY=$PWD ___ARISE_PHASE_STATUS=0 ___ARISE_EMPTY_DIRECTORY=
  ___arise_emit '"kind":"phase","message":"'"$___ARISE_RUNNING_PHASE"'"'
	# A signed manifest and a saved phase list can agree even when the
	# snapshot omitted a function body. Never silently use a default then.
	local ___ARISE_REQUIRED
	for ___ARISE_REQUIRED in ${___ARISE_REQUIRED_HOOKS-}; do
		if ! declare -F "$___ARISE_REQUIRED" >/dev/null; then
			printf 'saved environment missing required function %s\n' "$___ARISE_REQUIRED" >&2
			return 1
		fi
	done
	if [[ $___ARISE_RUNNING_PHASE == pkg_setup && ${___ARISE_DEFAULT_SETUP-} == 1 ]] && declare -F pkg_setup >/dev/null; then
		printf 'pkg_setup changed since preflight, refusing concurrent setup\n' >&2
		return 1
	fi
  local -r EBUILD_PHASE_FUNC=$___ARISE_RUNNING_PHASE
  local MERGE_TYPE=$___ARISE_MERGE_TYPE REPLACING_VERSIONS=$___ARISE_REPLACING REPLACED_BY_VERSION=$___ARISE_REPLACED_BY || return 125
  if [[ $___ARISE_EAPI == 9 ]]; then
	export -n MERGE_TYPE REPLACING_VERSIONS REPLACED_BY_VERSION
  else
	export MERGE_TYPE REPLACING_VERSIONS REPLACED_BY_VERSION
  fi
  # Function-local flags disappear before phase state is saved. Respect
  # existing jobservers and flags selected by an ebuild or its eclasses.
  if [[ $___ARISE_RUNNING_PHASE == src_compile && ${___ARISE_COMPILER_FIFO-} &&
        ${MAKEOPTS-} == "$___ARISE_COMPILER_OPTS" &&
        ${MAKEFLAGS-}${GNUMAKEFLAGS-}${MAKEOPTS-} != *--jobserver-* ]]; then
    local -x ___ARISE_SHARED_MAKE=1
    local -x MAKEFLAGS="${MAKEFLAGS-} --jobserver-auth=fifo:$___ARISE_COMPILER_FIFO"
    addwrite "$___ARISE_COMPILER_FIFO" || return
  fi
  local EBUILD_PHASE=${___ARISE_RUNNING_PHASE#src_}
  EBUILD_PHASE=${EBUILD_PHASE#pkg_}
  if [[ $___ARISE_EAPI == 9 ]]; then
	export -n EBUILD_PHASE EBUILD_PHASE_FUNC
  else
	export EBUILD_PHASE EBUILD_PHASE_FUNC
  fi
  ___arise_validate_source_directory || return
  ___ARISE_PHASE_DIRECTORY=${S:-${WORKDIR:-.}}
  case $___ARISE_RUNNING_PHASE in
    src_unpack) ___ARISE_PHASE_DIRECTORY=${WORKDIR:-.} ;;
    pkg_*)
		if [[ $___ARISE_EAPI == 8 || $___ARISE_EAPI == 9 ]]; then
			___ARISE_EMPTY_DIRECTORY=$(mktemp -d "${T:-${WORKDIR:-/tmp}}/.arise-empty.XXXXXXXX") || return
			___ARISE_PHASE_DIRECTORY=$___ARISE_EMPTY_DIRECTORY
		else
			___ARISE_PHASE_DIRECTORY=${WORKDIR:-.}
		fi
		;;
  esac
  if [[ $___ARISE_RUNNING_PHASE == src_* && $___ARISE_RUNNING_PHASE != src_unpack && ! -d $___ARISE_PHASE_DIRECTORY ]]; then
		local ___ARISE_PRIOR_PHASE ___ARISE_HAS_SOURCE_PHASE=0
		for ___ARISE_PRIOR_PHASE in src_unpack src_prepare src_configure src_compile src_test src_install; do
			declare -F "$___ARISE_PRIOR_PHASE" >/dev/null && ___ARISE_HAS_SOURCE_PHASE=1
			[[ $___ARISE_PRIOR_PHASE == "$___ARISE_RUNNING_PHASE" ]] && break
		done
		if [[ -z ${A-} && $___ARISE_HAS_SOURCE_PHASE == 0 ]]; then
			___ARISE_PHASE_DIRECTORY=${WORKDIR:-.}
		else
			printf 'source directory does not exist before %s: %s\n' "$___ARISE_RUNNING_PHASE" "$___ARISE_PHASE_DIRECTORY"
			return 1
		fi
  fi
  cd "$___ARISE_PHASE_DIRECTORY" || return
	# The phase subshell resets caught signals. Register its own owner
	# before running any package commands.
	trap 'exit 1' USR1
	local -x ___ARISE_COMMAND_OWNER=$BASHPID
	local -x ___ARISE_CMD_D=${D-} ___ARISE_CMD_EPREFIX=${EPREFIX-}
	local -x ___ARISE_CMD_EAPI=$EAPI ___ARISE_CMD_ED=${ED-} ___ARISE_CMD_T=${T-}
	local -x ___ARISE_CMD_PF=${PF-} ___ARISE_CMD_PN=${PN-} ___ARISE_CMD_SLOT=${SLOT-} ___ARISE_CMD_CATEGORY=${CATEGORY-}
	local -x ___ARISE_CMD_ROOT=${ROOT-} ___ARISE_CMD_EROOT=${EROOT-} ___ARISE_CMD_PHASE=$EBUILD_PHASE
	export ___ARISE_DIE_FILE ___ARISE_DESTTREE ___ARISE_INSDESTTREE ___ARISE_EXEDESTTREE ___ARISE_DOCDESTTREE
	___arise_export_options INS "${___ARISE_INSOPTIONS[@]}" || return
	___arise_export_options EXE "${___ARISE_EXEOPTIONS[@]}" || return
	___arise_export_options DIR "${___ARISE_DIROPTIONS[@]}" || return
	PATH=$___ARISE_COMMAND_DIR:$PATH
  # Package descendants must not hold the manager's event pipe open after
  # the worker exits. Bash restores this descriptor after the function call.
  if declare -F "$___ARISE_RUNNING_PHASE" >/dev/null; then
		if [[ $___ARISE_RUNNING_PHASE == pkg_config && ${___ARISE_CONFIG_INPUT-} ]]; then
			___ARISE_CONSOLE_ACTIVE=1 ___ARISE_TRACK_DIE=1 "$___ARISE_RUNNING_PHASE" 3>&- \
				<&"$___ARISE_CONFIG_INPUT" >&"$___ARISE_CONFIG_OUTPUT" 2>&"$___ARISE_CONFIG_ERROR" || ___ARISE_PHASE_STATUS=$?
		else
			___ARISE_TRACK_DIE=1 "$___ARISE_RUNNING_PHASE" 3>&- || ___ARISE_PHASE_STATUS=$?
		fi
		# Portage's __ebuild_phase intentionally discards a phase function's
		# ordinary return status. `die` exits the worker shell and remains fatal.
		# Status 125 is reserved for Arise protocol/sandbox safety violations.
		(( ___ARISE_PHASE_STATUS == 125 )) || ___ARISE_PHASE_STATUS=0
  else
    case $___ARISE_RUNNING_PHASE in
      src_unpack|src_prepare|src_configure|src_compile|src_test|src_install|pkg_pretend|pkg_setup|pkg_preinst|pkg_postinst|pkg_prerm|pkg_postrm|pkg_nofetch)
        ___ARISE_TRACK_DIE=1 "default_$___ARISE_RUNNING_PHASE" 3>&- || ___ARISE_PHASE_STATUS=$? ;;
      pkg_config|pkg_info) : ;;
      *) printf 'phase function %s is not defined\n' "$___ARISE_RUNNING_PHASE"; ___ARISE_PHASE_STATUS=127 ;;
    esac
  fi
	___arise_shell_compatibility || return 125
	PATH=${PATH//"$___ARISE_COMMAND_DIR:"/}
	[[ ! -s $___ARISE_DIE_FILE ]] || ___ARISE_PHASE_STATUS=1
	if (( ___ARISE_PHASE_STATUS == 0 )); then
		___arise_validate_source_directory || ___ARISE_PHASE_STATUS=$?
	fi
	if (( ___ARISE_PHASE_STATUS == 0 )) && [[ $___ARISE_RUNNING_PHASE == src_install ]]; then
		___arise_run_install_qa_checks || ___ARISE_PHASE_STATUS=$?
	fi
	if (( ___ARISE_PHASE_STATUS == 0 )) && [[ $___ARISE_RUNNING_PHASE == src_install ]]; then
		___arise_finalize_install_image || ___ARISE_PHASE_STATUS=$?
	fi
  cd "$___ARISE_OLD_DIRECTORY" || return
  [[ ! $___ARISE_EMPTY_DIRECTORY ]] || rm -rf -- "$___ARISE_EMPTY_DIRECTORY"
  ___ARISE_LAST_PHASE=$___ARISE_RUNNING_PHASE
  return "$___ARISE_PHASE_STATUS"
}

___arise_save_phase_environment() {
	local ___ARISE_SAVE_OUTPUT=${___ARISE_SAVE_ENVIRONMENT-} ___ARISE_SAVE_TEMPORARY
	[[ $___ARISE_SAVE_OUTPUT ]] || return 0
	[[ ${___ARISE_LAST_PHASE-} != pkg_pretend ]] || return 0
	___ARISE_SAVE_TEMPORARY=$(mktemp "${___ARISE_SAVE_OUTPUT}.tmp.XXXXXXXX") || return
	if ___arise_write_phase_environment >"$___ARISE_SAVE_TEMPORARY" && chmod 0644 "$___ARISE_SAVE_TEMPORARY" && mv -f -- "$___ARISE_SAVE_TEMPORARY" "$___ARISE_SAVE_OUTPUT"; then
		return 0
	fi
	rm -f -- "$___ARISE_SAVE_TEMPORARY"
	return 1
}

if (( ___ARISE_STATUS == 0 )) && [[ $___ARISE_COMMAND == discover_phases ]]; then
  for phase in pkg_pretend pkg_setup src_unpack src_prepare src_configure src_compile src_test src_install pkg_preinst pkg_postinst pkg_prerm pkg_postrm pkg_config pkg_info pkg_nofetch; do
    declare -F "$phase" >/dev/null && ___arise_emit '"kind":"phase","message":"'"$phase"'"'
  done
	# During a verified binary install, import the Portage shell without
	# dispatching a hook. Normal discovery has no output path.
	if [[ ${___ARISE_SAVE_ENVIRONMENT-} ]]; then
		___arise_save_phase_environment >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
	fi
elif (( ___ARISE_STATUS == 0 )) && [[ $___ARISE_COMMAND == run_phase ]]; then
	  (
		___arise_run_one_phase "$___ARISE_PHASE" || exit $?
		[[ ${___ARISE_EMIT_METADATA-} != 1 ]] || ___arise_emit_metadata
		___arise_save_phase_environment
	  ) >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
elif (( ___ARISE_STATUS == 0 )) && [[ $___ARISE_COMMAND == run_phases ]]; then
	  (
	    while IFS= read -r ___ARISE_BATCH_PHASE; do
	      [[ $___ARISE_BATCH_PHASE ]] || continue
	      ___arise_run_one_phase "$___ARISE_BATCH_PHASE" || exit $?
	    done <<< "${___ARISE_PHASES-}"
		[[ ${___ARISE_EMIT_METADATA-} != 1 ]] || ___arise_emit_metadata
		___arise_save_phase_environment
	  ) >>"$___ARISE_LOG_FILE" 2>&1 || ___ARISE_STATUS=$?
fi
___arise_drain_log < "$___ARISE_LOG_FILE" || exit 1
rm -f -- "$___ARISE_LOG_FILE"
___ARISE_LOG_FILE=
___ARISE_RESULT_EMITTED=1
___arise_emit '"kind":"result",'"$___ARISE_RESULT_CLASS"'"exit_code":'"$___ARISE_STATUS"
rm -f -- "$___ARISE_SEQUENCE_FILE"
___ARISE_SEQUENCE_FILE=
exit "$___ARISE_STATUS"
