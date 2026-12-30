"""Run make tui, then python3 site/record_dashboard.py on a Gentoo host.
Requires the isolated terminal lab, pyte, Pillow, DejaVu fonts, and ffmpeg.
Only settled terminal screens are recorded. Each step pauses for reading.
"""
import codecs
import hashlib
from itertools import groupby
import os
from pathlib import Path
import pty
import runpy
import select
import subprocess
import tempfile
import termios
import time

import pyte
from PIL import Image, ImageDraw, ImageFont
from render_benchmarks import PALETTE, font

ROOT = Path(__file__).resolve().parents[1]
LAB = runpy.run_path(str(ROOT / "scripts/check-parallel-resume.py"))
BINARY = ROOT / "arise-tui"
OUT = ROOT / "site/assets/dashboard"
COLS, ROWS = 96, 22
KEYS = {"Space": " ", "Enter": "\r", "Tab": "\t", "End": "\x1b[F"}
SESSIONS = {
	"use": (["search", "--tui", "lantern"], [
		("", "Find the photo browser", "A terminal photo browser"),
		("p", "Preview the build with the default flags", "D DOT"),
		("Space", "Enable AVIF and check the extra dependencies", "app-misc/avif-codec"),
		("u", "Undo the flag change and compare plans", "D DOT"),
		("y", "Bring the AVIF plan back", "app-misc/avif-codec"),
		("P", "Review the USE edit before installing", "Review package.use"),
	]),
	"conflict": (["explore", "app-misc/viewer"], [
		("", "Video needs a decoder built with fast support", "compare USE fixes"),
		("f", "Keep video and rebuild the decoder", "Option 1/2"),
		("j", "Compare the cost of disabling video instead", "Option 2/2"),
		("Enter", "Try the one-build plan in memory", "package.use  app-misc/viewer:0 -video"),
		("u", "Undo the trial and return to the conflict", "compare USE fixes"),
	]),
	"slots": (["slots", "--tui", "app-misc/render"], [
		("", "Studio still uses slot 1", "app-misc/render:1/1="),
		("j", "Slot 2 is also installed", "Slot 2   Subslot 2"),
		("k", "Select the older version", "Slot 1   Subslot 1"),
		("d", "Check removal before breaking Studio", "required by app-misc/studio-1"),
	]),
	"binary": (["slots", "--tui", "app-misc/paint"], [
		("", "Start from the installed build of Paint", "app-misc/paint-1::gentoo"),
		("b", "The cached build adds JPEG support", "+ jpeg"),
		("Tab", "Compare the installed and cached compiler flags", ' + "-O2"'),
		("End", "Check what the archive can actually prove", "Keep the source build"),
	]),
	"config": (["dispatch-conf", "--tui"], [
		("", "Find the protected configuration update", "lantern.conf"),
		("Enter", "Compare the local file with the incoming defaults", "Proposed file"),
		("Tab", "Expand the diff and check the port change", "8080"),
		("Tab", "Return to the list of settings", "Proposed file"),
		("End", "Choose the new compression setting", "New option"),
		("Space", "Include only this addition", "1 addition"),
		("u", "Check the proposed file for the original port", "Review only"),
	]),
}


def prepare(root):
	LAB["prepare"](root)
	write = LAB["write"]
	repo = root / "var/db/repos/gentoo"
	write(repo / "profiles/use.desc", "avif - Decode AVIF images\njpeg - Decode JPEG images\npng - Decode PNG images\n")
	for package, description, flags, deps in [
		("lantern", "A terminal photo browser", "avif +jpeg +png", "avif? ( app-misc/avif-codec )"),
		("avif-codec", "AVIF decoder", "", "app-misc/pixels"),
		("pixels", "Pixel utilities", "", ""),
		("viewer", "Video player", "+video", "video? ( app-misc/decoder[fast] )"),
		("decoder", "Video decoder", "fast", ""),
	]:
		write(repo / "app-misc" / package / (package + "-1.ebuild"),
			'EAPI=8\nSLOT="0"\nLICENSE="MIT"\nKEYWORDS="amd64"\nHOMEPAGE="https://example.org"\n'
			f'DESCRIPTION="{description}"\nIUSE="{flags}"\nRDEPEND="{deps}"\n')
	log = []
	start = int(time.time()) - 86400
	for package, duration in [("lantern", 30), ("avif-codec", 100), ("pixels", 20)]:
		merge = f"emerge (1 of 1) app-misc/{package}-1 to /"
		log.extend([f"{start}:  >>> {merge}", f"{start + duration}:  ::: completed {merge}"])
		start += duration + 1
	write(root / "var/log/emerge.log", "\n".join(log) + "\n")
	config = root / "etc/portage/make.conf"
	write(config, config.read_text() + 'CONFIG_PROTECT="/etc"\n')
	write(root / "etc/dispatch-conf.conf",
		"archive-dir=/etc/config-archive\ndiff=diff -u %s %s\nreplace-cvs=no\nreplace-wscomments=no\n")
	write(root / "etc/lantern.conf", "port=9090\nworkers=4\ncache_dir=/var/cache/lantern\n")
	write(root / "etc/._cfg0000_lantern.conf", "port=8080\nworkers=8\ncache_dir=/var/cache/lantern\ncompression=yes\n")
	write(repo / "app-misc/paint/paint-1.ebuild", LAB["EBUILD"] + '\nIUSE="+png +jpeg"\n')
	write(config, config.read_text() + 'CFLAGS="-O2"\n')
	for pkg, slot, deps in [
		("render-1", "1/1", ""), ("render-2", "2/2", ""),
		("studio-1", "0", "app-misc/render:1/1="), ("paint-1", "0", ""),
	]:
		fields = dict(EAPI="8", SLOT=slot, repository="gentoo", CONTENTS="", RDEPEND=deps)
		if pkg == "paint-1":
			fields.update(IUSE="png jpeg", USE="amd64 png", CFLAGS="-O3", CHOST="x86_64-pc-linux-gnu")
		for key, value in fields.items():
			write(root / "var/db/pkg/app-misc" / pkg / key, value + "\n")
	write(repo / "profiles/local/packages", "*app-misc/studio\n")
	write(root / "var/lib/portage/world", "app-misc/studio\n")
	run = LAB["isolated_runner"](root, BINARY)
	run(["/arise", "index"], 0)
	run(["/arise", "--buildpkgonly", "install", "app-misc/paint"], 0)


def capture(root, args, steps):
	cmd = LAB["isolated_command"](root, BINARY) + [
		"--unsetenv", "NOCOLOR", "--setenv", "TERM", "xterm-256color",
		"--setenv", "COLORTERM", "truecolor", "/arise", "--pretend", *args]
	screen = pyte.Screen(COLS, ROWS)
	stream = pyte.Stream(screen)
	decode = codecs.getincrementaldecoder("utf8")()
	master, slave = pty.openpty()
	termios.tcsetwinsize(slave, (ROWS, COLS))
	child = subprocess.Popen(cmd, stdin=slave, stdout=slave, stderr=slave)
	os.close(slave)

	def interact(key, expected):
		if key:
			os.write(master, KEYS.get(key, key).encode())
		deadline = time.monotonic() + 8
		changed = False
		while time.monotonic() < deadline:
			if select.select([master], [], [], 0.25)[0]:
				stream.feed(decode.decode(os.read(master, 65536)))
				changed = True
				continue
			if changed and expected in "\n".join(screen.display):
				return
		raise RuntimeError(f"Waiting for {expected!r}\n" + "\n".join(screen.display))

	try:
		for key, caption, expected in steps:
			interact(key, expected)
			yield screen
		if args[0] == "search":
			interact("q", "Discard pending")
			os.write(master, b"y")
		else:
			os.write(master, b"q")
		if child.wait(timeout=5):
			raise RuntimeError("Dashboard exited unsuccessfully")
	finally:
		if child.poll() is None:
			child.kill()
			child.wait()
		os.close(master)


SIZE = (1440, 864)
FPS = 8
BG = "#101b22"
ACCENT = "#77e5d2"


def color(name, default):
	if name == "default":
		return default
	return PALETTE[name] if name in PALETTE else "#" + name


def frame(screen, key, caption, step, count):
	image = Image.new("RGB", SIZE, BG)
	draw = ImageDraw.Draw(image)
	draw.rectangle((0, 0, SIZE[0], 91), fill="#1e303a")
	draw.rounded_rectangle((44, 21, 158, 70), radius=9, fill=ACCENT)
	draw.text((101, 45), key or "Start", font=font(True), fill=BG, anchor="mm")
	draw.text((185, 45), caption, font=font(True), fill="#ffffff", anchor="lm")
	draw.text((1396, 45), f"{step} / {count}", font=font(False), fill="#b8ced9", anchor="rm")
	for y in range(ROWS):
		row = screen.buffer[y]
		x, top = 48, 117 + 30*y
		for style, cells in groupby((row[i] for i in range(COLS)), lambda c: (c.fg, c.bg, c.bold, c.reverse)):
			fg, bg, bold, reverse = style
			fg, bg = color(fg, PALETTE["default"]), color(bg, BG)
			if reverse:
				fg, bg = bg, fg
			run = list(cells)
			end = x + len(run)*14
			if bg != BG:
				draw.rectangle((x, top, end-1, top+29), fill=bg)
			draw.text((x, top+14), "".join(c.data for c in run), font=font(bold), fill=fg, anchor="lm")
			x = end
	draw.text((48, 818), "ARISE   /   Dashboard", font=font(True), fill=ACCENT, anchor="lm")
	draw.text((1392, 818), "Sample system   ·   Review only", font=font(False), fill="#b8ced9", anchor="rm")
	return image


def encode(images, dest, digest):
	width, height = SIZE
	cmd = ["ffmpeg", "-v", "error", "-y", "-f", "rawvideo", "-pix_fmt", "rgb24",
		"-s", f"{width}x{height}", "-r", str(FPS), "-i", "-", "-an", "-c:v", "libx264",
		"-threads", "4", "-preset", "veryfast", "-crf", "14", "-pix_fmt", "yuv420p",
		"-metadata", "comment=sha256:" + digest, "-movflags", "+faststart", str(dest)]
	with subprocess.Popen(cmd, stdin=subprocess.PIPE) as proc:
		for i, image in enumerate(images):
			draw = ImageDraw.Draw(image)
			frames = FPS * (5 if i == len(images)-1 else 4)
			for n in range(frames):
				draw.rectangle((0, 87, int(width*(i+(n+1)/frames)/len(images)), 91), fill=ACCENT)
				proc.stdin.write(image.tobytes())
		proc.stdin.close()
		if proc.wait():
			raise RuntimeError(f"Could not encode {dest}")


def record(root, output, name, args, steps):
	command = "./arise-tui --pretend " + " ".join(args)
	text = [command, "Isolated example with sample packages, merge times, and settings. Steps pause for reading."]
	images = []
	for i, screen in enumerate(capture(root, args, steps)):
		key, caption, _ = steps[i]
		display = "\n".join(line.rstrip() for line in screen.display).rstrip()
		if name == "use" and i in (1, 2, 3, 4):
			if ("app-misc/pixels-1" in display) != (i in (2, 4)):
				raise RuntimeError("Unexpected dependency preview")
		if name == "config" and key == "u":
			if "port=9090" not in display or "compression=yes" not in display or "port=8080" in display:
				raise RuntimeError("Unexpected proposed configuration")
		text.append(f"{i+1}. [{key or 'Start'}] {caption}\n\n{display}")
		images.append(frame(screen, key, caption, i+1, len(steps)))
	transcript = ("\n\n".join(text) + "\n").encode()
	encode(images, output / (name + ".mp4"), hashlib.sha256(transcript).hexdigest())
	images[3 if name == "slots" else 2].save(output / (name + ".png"))
	(output / (name + ".txt")).write_bytes(transcript)


def state(root):
	return {str(p.relative_to(root)): p.read_bytes()
		for directory in ("etc", "var/db/pkg", "var/lib/portage")
		for p in (root / directory).rglob("*") if not p.is_symlink() and p.is_file()}


if __name__ == "__main__":
	with tempfile.TemporaryDirectory() as tmp, tempfile.TemporaryDirectory(dir=OUT.parent) as staging:
		root = Path(tmp)
		output = Path(staging)
		prepare(root)
		before = state(root)
		for name, session in SESSIONS.items():
			record(root, output, name, *session)
			if state(root) != before:
				raise RuntimeError(f"{name} modified the sample system")
		OUT.mkdir(exist_ok=True)
		for asset in output.iterdir():
			asset.replace(OUT / asset.name)
