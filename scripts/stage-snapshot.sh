#!/bin/bash
# Only the disposable stage clone has a snapshot folder and the second drive.
[[ -b /dev/vdb && -f /lab/snapshot/phase && -f /lab/target/.arise-rehearsal ]] || exit 2
grep -qw arise_lab=1 /proc/cmdline || exit 2
exec >/dev/ttyS0 2>&1
export PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/root USER=root LOGNAME=root LANG=C SHELL=/bin/bash NOCOLOR=true
layout=$(</lab/layout)
phase=$(</lab/snapshot/phase)
[[ $phase =~ ^[123]$ ]] || exit 2
# systemd can leave an unterminated status line on the serial console.
printf '\nLAB boot %s\n' "$(</proc/sys/kernel/random/boot_id)"
finish() {
	echo "LAB $1 $layout $phase"
	sync
	reboot
}
trap 'finish failed' EXIT
echo "LAB clock $(date +%s)"
case $layout in
	openrc-splitusr|openrc)
		[[ -d /run/openrc ]] || exit 1
		if [[ $layout == openrc ]]; then
			[[ /bin -ef /usr/bin ]] || exit 1
		else
			[[ ! /bin -ef /usr/bin ]] || exit 1
		fi
		if [[ ! -e /sys/class/rtc/rtc0 ]]; then
			rc-service hwclock status || exit 1
		fi
		;;
	systemd)
		[[ $(</proc/1/comm) == systemd && /bin -ef /usr/bin ]] || exit 1
		if [[ -f /lab/check-resolved ]]; then
			systemctl is-active --quiet systemd-resolved &&
				grep -qi ' 3500007F:0035 ' /proc/net/udp &&
				resolvectl query localhost || exit 1
		fi
		;;
	*) exit 2 ;;
esac
mkdir -p /var/db/repos/gentoo && mount -t ext4 -o ro,noload /dev/vdb /var/db/repos/gentoo || exit 1
cd /lab/snapshot || exit 1
python3 trial.py || exit 1
if [[ $phase == 3 ]]; then
	case $layout in
		systemd) unlink /etc/systemd/system/multi-user.target.wants/arise-lab.service || exit 1 ;;
		openrc-splitusr|openrc) unlink /etc/local.d/arise.start || exit 1 ;;
	esac
fi
trap - EXIT
finish passed
