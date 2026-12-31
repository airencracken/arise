#!/bin/sh
# Install the authenticated stage inside the isolated guest, with real uid/gid.
[ "$$" = 1 ] && [ -b /dev/vdb ] && [ -f /lab/layout ] || exit 2
export PATH=/bin
finish() {
	echo "LAB $1"
	busybox sync
	busybox reboot -f
	while true; do busybox sleep 1; done
}
busybox mount -n -t ext4 /dev/vdb /mnt || finish failed
if [ ! -f /stage.tar.xz ]; then
	[ -f /mnt/lab/target/.arise-rehearsal ] && [ ! -e /mnt/lab/snapshot ] &&
		busybox cmp /lab/layout /mnt/lab/layout &&
		[ "$(busybox cat /mnt/lab/target/phase)" = 8 ] || finish failed
	busybox cp -a /lab/snapshot /mnt/lab/ || finish failed
	busybox cp /lab/service /mnt/lab/service || finish failed
else
	/bin/tar --numeric-owner --xattrs --xattrs-include='*' -xJpf /stage.tar.xz -C /mnt || finish failed
	busybox cp -a /lab /mnt/ || finish failed
	echo '/dev/vda / ext4 defaults 0 1' > /mnt/etc/fstab || finish failed
fi
cd /mnt || finish failed
case "$(busybox cat lab/layout)" in
	systemd)
		busybox mkdir -p etc/systemd/system/multi-user.target.wants || finish failed
		busybox ln -s ../arise-lab.service etc/systemd/system/multi-user.target.wants/arise-lab.service || finish failed
		busybox cat >etc/systemd/system/arise-lab.service <<'UNIT' || finish failed
[Unit]
After=local-fs.target systemd-user-sessions.service systemd-resolved.service
[Service]
Type=oneshot
ExecStart=/lab/service
TimeoutStartSec=450
UNIT
		;;
	openrc-splitusr|openrc)
		busybox mkdir -p etc/local.d etc/runlevels/default || finish failed
		# A software clock initialized from the last shutdown can move
		# guest time backwards. Keep the hypervisor time when there is no RTC.
		busybox mount -t sysfs sysfs /sys || finish failed
		if [ ! -e /sys/class/rtc/rtc0 ] && [ -L etc/runlevels/boot/hwclock ]; then
			printf '\nclock_hctosys="NO"\nclock_systohc="NO"\nclock_adjfile="NO"\n' >> etc/conf.d/hwclock || finish failed
			echo 'LAB keeping hypervisor time (no rtc0)'
		fi
		busybox umount /sys || finish failed
		busybox ln -sf /etc/init.d/local etc/runlevels/default/local || finish failed
		busybox ln -s /lab/service etc/local.d/arise.start || finish failed
		;;
	*) finish failed ;;
esac
cd / || finish failed
busybox umount /mnt || finish failed
finish prepared
