#!/bin/bash
# Run only inside the generated guest. Keep the installed stage and trial VDB separate.
[[ -b /dev/vda && -f /lab/target/.arise-rehearsal && -f /lab/layout ]] || exit 2
grep -qw arise_lab=1 /proc/cmdline || exit 2
exec >/dev/ttyS0 2>&1
export PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/root USER=root LOGNAME=root LANG=C SHELL=/bin/bash
layout=$(</lab/layout)
phase=$(</lab/target/phase)
[[ $phase =~ ^[1-7]$ ]] || exit 2
# systemd can leave an unterminated status line on the serial console.
printf '\nLAB boot %s\n' "$(</proc/sys/kernel/random/boot_id)"
echo "LAB clock $(date +%s)"
finish() {
	echo "LAB $1 $layout $phase"
	sync
	reboot
}
trap 'finish failed' EXIT
case "$layout" in
	systemd) [[ $(</proc/1/comm) == systemd && -L /bin && /bin -ef /usr/bin ]] || exit 1 ;;
	openrc-splitusr) [[ ! -L /bin && ! /bin -ef /usr/bin && -d /run/openrc ]] || exit 1 ;;
	*) exit 2 ;;
esac
if [[ -f /lab/check-resolved ]]; then
	systemctl is-active --quiet systemd-resolved &&
		grep -qi ' 3500007F:0035 ' /proc/net/udp &&
		resolvectl query localhost || exit 1
	echo "LAB resolved ready"
fi
# The launchers are on the real stage, outside the workload chroot.
arise=/lab/target/arise
dispatchers=(/usr/bin/python-exec2c /usr/lib/python-exec/python-exec2)
case $phase in
	1)
		python3 -V && emerge --version || exit 1
		mkdir /lab/backup || exit 1
		for path in "${dispatchers[@]}"; do
			[[ -f $path && ! -L $path ]] || exit 1
			mkdir -p "/lab/backup${path%/*}" && mv "$path" "/lab/backup$path" || exit 1
		done
		;;
	2)
		if python3 -V || emerge --version; then exit 1; fi
		if "$arise" --json rescue launchers >/lab/blocked; then exit 1; fi
		grep -q '"blocked":' /lab/blocked || exit 1
		if grep -q '"plan_sha256":' /lab/blocked; then exit 1; fi
		"$arise" --json rescue launchers --from-root /lab/backup > /lab/preview || exit 1
		cat /lab/preview
		[[ $(grep -o '"package":' /lab/preview | wc -l) == 2 ]] || exit 1
		plan=$(sed -n 's/.*"plan_sha256":"\([0-9a-f]*\)".*/\1/p' /lab/preview)
		[[ $plan =~ ^[0-9a-f]{64}$ ]] || exit 1
		for path in "${dispatchers[@]}"; do
			[[ ! -e $path ]] && grep -Fq "\"path\":\"$path\"" /lab/preview || exit 1
		done
		"$arise" --approve-plan-sha256 "$plan" rescue launchers --from-root /lab/backup --fix || exit 1
		;;
esac
if [[ $phase != 1 ]]; then
	for path in "${dispatchers[@]}"; do
		cmp "$path" "/lab/backup$path" || exit 1
	done
	python3 -V && emerge --version || exit 1
	echo "LAB launchers verified"
fi
cd /lab/target || exit 1
if [[ $phase == 1 ]]; then
	for path in passwd group ld.so.cache sandbox.conf env.d/00glibc; do
		cp "/etc/$path" "etc/$path" || exit 1
	done
	for path in sandbox.d ld.so.conf.d; do
		if [[ -d /etc/$path ]]; then cp -a "/etc/$path" etc/ || exit 1; fi
	done
fi
for path in dev proc sys usr bin sbin lib lib64; do
	if [[ -L /$path ]]; then
		[[ -L $path ]] || cp -a "/$path" . || exit 1
	else
		mkdir -p "$path" && mount --bind "/$path" "$path" || exit 1
	fi
done
if ((phase <= 5)); then
	chroot . /bin/bash -x /trial || exit 1
fi
if ((phase >= 5)); then
	python3 /lab/history.py "$phase" || exit 1
fi
if [[ $phase == 7 ]]; then
	case $layout in
		systemd) unlink /etc/systemd/system/multi-user.target.wants/arise-lab.service || exit 1 ;;
		openrc-splitusr) unlink /etc/local.d/arise.start || exit 1 ;;
	esac
fi
trap - EXIT
finish passed
