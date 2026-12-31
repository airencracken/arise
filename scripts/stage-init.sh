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
/bin/tar --numeric-owner --xattrs --xattrs-include='*' -xJpf /stage.tar.xz -C /mnt || finish failed
busybox cp -a /lab /mnt/ || finish failed
cd /mnt || finish failed
echo '/dev/vda / ext4 defaults 0 1' > etc/fstab || finish failed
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
TimeoutStartSec=150
UNIT
		;;
	openrc-splitusr)
		busybox mkdir -p etc/local.d etc/runlevels/default || finish failed
		busybox ln -sf /etc/init.d/local etc/runlevels/default/local || finish failed
		busybox ln -s /lab/service etc/local.d/arise.start || finish failed
		;;
	*) finish failed ;;
esac
cd / || finish failed
busybox umount /mnt || finish failed
finish prepared
