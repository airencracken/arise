#!/bin/bash
# Only the disposable root prepared by check-long-lived.py contains this file.
[[ -f /.arise-rehearsal && -x /arise && -f /phase ]] || exit 2
export PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/root USER=root LOGNAME=root NOCOLOR=true
cd /root || exit 1
repo=/var/db/repos/gentoo
config=/etc/portage
world=/var/lib/portage/world
checkpoint=/var/tmp/arise/resume
read -r phase </phase || exit 1

verify_state() {
	local version=$1 category=$2 flags=$3
	[[ $(<"$world") == "$category/ledger" ]] &&
	grep -qx 'region=local' /etc/ledger.conf &&
	grep -qw audit "/var/db/pkg/$category/ledger-$version/USE" &&
	[[ $(/opt/ledger) == "$version $flags preserved local" ]]
}

accept_plan() {
	local name=$1
	shift
	/arise --pretend --save-plan "/$name.json" "$@" &&
	/arise --approve-plan "/$name.json" "$@"
}

check_idle() {
	local attempt
	for ((attempt=0;attempt<2;attempt++)); do
		/arise --json -puDN @world > /idle.json &&
		grep -Eq '"actions": *\[\]' /idle.json &&
		grep -Eq '"complete": *true' /idle.json || return 1
		if grep -Eq '"(deferred_updates|uninstall)":' /idle.json; then return 1; fi
	done
	/arise doctor health
}

interrupt_upgrade() {
	touch /hold || return 1
	/arise --jobs=1 -uDN @world &
	local pid=$! tries
	for ((tries=0;tries<800;tries++)); do
		if [[ -n $(find /var/tmp/arise -name ledger-ready -print -quit) ]]; then
			kill -TERM "$pid" || return 1
			break
		fi
		kill -0 "$pid" 2>/dev/null || return 1
		sleep .05
	done
	wait "$pid"
	[[ $? == 130 && -s "$checkpoint" ]] || return 1
	/arise --json doctor health > /interrupted.json
	[[ $? == 1 ]] && grep -q '"area":"checkpoint"' /interrupted.json &&
	mv /hold /released
}

case "$phase" in
	1)
		printf 'app-misc/ledger\n' > "$world" &&
		/arise index && accept_plan initial -uDN @world &&
		/arise --json history changes > /initial-changes.json &&
		grep -q '"baseline":' /initial-changes.json &&
		grep -q '"changes":\[\]' /initial-changes.json &&
		printf 'region=local\n' > /etc/ledger.conf &&
		printf 'preserved\n' > /var/lib/ledger-state &&
		verify_state 1 app-misc audit && check_idle || exit 1
		;;
	2)
		verify_state 1 app-misc audit &&
		mv "$repo/app-misc/ledger" /retired &&
		mv /snapshot2/ledger "$repo/app-admin/" &&
		mv /snapshot2/updates "$repo/profiles/" &&
		ln -sfn "$repo/profiles/current" "$config/make.profile" || exit 1
		news="$repo/metadata/news/2026-12-01-ledger"
		mkdir -p "$news" &&
		printf '%s\n' 'Title: Ledger migration' 'Revision: 1' 'News-Item-Format: 2.0' \
			'Display-If-Installed: app-misc/ledger' 'Display-If-Keyword: amd64' \
			'Display-If-Profile: current' '' 'touch /news-executed' > "$news/2026-12-01-ledger.en.txt" &&
		/arise index &&
		/arise --json history changes > /before-move.json &&
		grep -q 'Ledger migration' /before-move.json &&
		[[ ! -e /news-executed ]] &&
		grep -q '"subject":"profile","kind":"changed"' /before-move.json &&
		grep -q '"subject":"app-misc/ledger","kind":"review".*"after":"app-admin/ledger"' /before-move.json &&
		/arise history changes > /before-move.txt &&
		grep -q 'review the old name in package.use' /before-move.txt &&
		accept_plan move maintain moveinst --fix &&
		accept_plan world maintain world --fix || exit 1
		/arise --json -puDN @world > /skipped.json &&
		grep -q 'arise --pretend =app-admin/ledger-2::gentoo' /skipped.json &&
		/arise -puDN @world > /skipped.txt &&
		grep -q 'arise --pretend =app-admin/ledger-2::gentoo' /skipped.txt &&
		grep -q 'No package changes planned' /skipped.txt || exit 1
		/arise --json --pretend =app-admin/ledger-2::gentoo > /moved.json
		preview_rc=$?
		[[ $preview_rc == 1 ]] && grep -q '"stale-use-rule"' /moved.json &&
		grep -q '"status": "verified"' /moved.json &&
		[[ $(<"$config/package.use") == 'app-misc/ledger audit' ]] &&
		printf 'app-admin/ledger audit\n' > "$config/package.use" &&
		accept_plan upgrade -uDN @world &&
		verify_state 2 app-admin audit+trace || exit 1
		/arise --json doctor health > /protected.json
		[[ $? == 1 ]] && grep -q '"area":"config"' /protected.json &&
		/arise dispatch-conf /etc/ledger.conf <<< $'a\nu' &&
		grep -qx 'rotation=7' /etc/ledger.conf &&
		verify_state 2 app-admin audit+trace && check_idle || exit 1
		;;
	3)
		verify_state 2 app-admin audit+trace &&
		grep -qx 'rotation=7' /etc/ledger.conf &&
		mv "$repo/app-admin/ledger" /previous &&
		mv /snapshot6/ledger "$repo/app-admin/" &&
		/arise index && interrupt_upgrade && verify_state 2 app-admin audit+trace &&
		/arise --json history changes > /after-interruption.json &&
		grep -q '"subject":"app-admin/ledger-2::gentoo","kind":"removed"' /after-interruption.json &&
		grep -q '"subject":"app-admin/ledger-6::gentoo","kind":"added"' /after-interruption.json || exit 1
		;;
	4)
		verify_state 2 app-admin audit+trace &&
		[[ -s "$checkpoint" ]] && /arise --pretend --resume &&
		/arise --resume && [[ ! -e "$checkpoint" ]] &&
		/arise dispatch-conf /etc/ledger.conf </dev/null &&
		verify_state 6 app-admin audit+trace && check_idle || exit 1
		;;
	5)
		verify_state 6 app-admin audit+trace &&
		grep -qx 'rotation=7' /etc/ledger.conf &&
		accept_plan extra --oneshot install app-misc/alpha &&
		accept_plan remove uninstall app-misc/alpha &&
		[[ ! -e /opt/arise-test/alpha.o ]] &&
		verify_state 6 app-admin audit+trace && check_idle &&
		/arise --json history changes > /final-changes.json &&
		grep -q '"area":"installed","subject":"app-admin/ledger-6","kind":"added"' /final-changes.json &&
		/arise --json history transactions alpha > /removed.json &&
		grep -q '"matched":2,' /removed.json &&
		grep -q '"operation":"uninstall","status":"completed"' /removed.json &&
		/arise --verbose history transactions &&
		/arise --json history transactions > /history.json &&
		grep -q '"status":"interrupted"' /history.json &&
		grep -q '"operation":"resume","status":"completed"' /history.json &&
		grep -q '::: completed emerge .*app-admin/ledger-6' /var/log/emerge.log || exit 1
		;;
	*) exit 2 ;;
esac
echo "PASS snapshot step $phase"
echo "$((phase+1))" > /phase || exit 1
