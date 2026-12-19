#!/bin/sh
# Minimal PID 1 for the isolated Firecracker rehearsal.
if [ "$$" != 1 ] || [ ! -f /target/.arise-rehearsal ]; then exit 2; fi
export PATH=/bin:/usr/bin HOME=/root USER=root LANG=C SHELL=/bin/bash
bb=/bin/busybox
finish() {
	echo "LAB exit $1"
	$bb sync
	$bb mount -o remount,ro -t ext4 /dev/vda / || echo 'LAB remount failed'
	$bb reboot -f
	while true; do $bb sleep 1; done
}
$bb mount -t proc proc /proc || finish 1
$bb mount -t sysfs sys /sys || finish 1
$bb mount -t ext4 -o ro,noload /dev/vdb /mnt || finish 1
$bb ln -s /proc/self/fd /dev/fd || finish 1
$bb mkdir -p /dev/shm || finish 1
echo "BOOT $($bb cat /proc/sys/kernel/random/boot_id)"
for path in dev proc sys; do
	$bb mount --bind "/$path" "/target/$path" || finish 1
done
for path in usr bin sbin lib lib64; do
	$bb mount --bind "/mnt/$path" "/target/$path" || finish 1
done
$bb chroot /target /bin/bash -x /trial || finish 1
finish 0
