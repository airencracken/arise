"""Render a recorded event log at 1x. Requires Pillow, fontconfig and FFmpeg."""
from functools import cache
import hashlib
import json
import math
from pathlib import Path
import subprocess
import sys

from PIL import Image, ImageDraw, ImageFont

from record_benchmarks import TARGETS, verify

FPS = 30
SIZE = (1440, 810)
INK, MUTED, RULE = "#fbfaf6", "#b2c3ca", "#33444e"
COLORS = ("#94cafa", "#9cdeca", "#ff895d")


@cache
def font(size, face):
	family = {"label": "Noto Sans:style=Bold", "mono": "DejaVu Sans Mono",
		"clock": "DejaVu Sans Mono:style=Bold"}[face]
	path = subprocess.check_output(["fc-match", "-f", "%{file}", family], text=True)
	return ImageFont.truetype(path, size)


def frame(data, now, duration):
	search = data["workload"] == "search"
	im = Image.new("RGB", SIZE, "#101d24")
	draw = ImageDraw.Draw(im)

	def text(x, y, value, size=23, color=INK, face="label", anchor="lm"):
		draw.text((x, y), value, font=font(size, face), fill=color, anchor=anchor)

	# Project mark, followed by the workload and a shared time scale.
	draw.polygon([(46, 83), (70, 41), (74, 41), (98, 83), (86, 83), (72, 58), (58, 83)], "#ff7041")
	draw.polygon([(64, 83), (72, 69), (80, 83)], "#ff7041")
	text(120, 62, "Three package searches" if search else "Twenty backend choices", 42)
	text(1394, 62, "1×   /   ELAPSED TIME", 23, MUTED, "mono", "rm")
	sub = "Firefox, Chromium and Thunderbird   /   3 commands per tool" if search else "Pretend plan   /   20 version pins and 1 client   /   41 new packages"
	text(48, 128, sub, 25, MUTED, "mono")
	for i, (tool, batch) in enumerate(data["runs"].items()):
		x = 44 + i * 458
		end = batch[-1]["end_us"]
		done = now >= end
		accent = COLORS[i]
		draw.rounded_rectangle((x, 180, x + 436, 705), radius=18, fill="#192b35", outline=RULE, width=2)
		left = x + 24
		text(left, 228, tool, 37, accent)
		version = data["versions"][tool].split()[-1]
		text(x + 412, 228, version, 21, MUTED, "mono", "rm")
		text(left, 312, f"{min(end, max(0, now))/1e6:.3f} s", 64, INK, "clock")
		draw.rounded_rectangle((left, 369, left + 388, 380), radius=5, fill=RULE)
		width = round(388 * min(end, max(0, now)) / duration)
		if width:
			draw.rounded_rectangle((left, 369, left + width, 380), radius=min(5, width // 2), fill=accent)
		current = max((j for j, run in enumerate(batch) if run["start_us"] <= now), default=0)
		run = batch[current]
		args = run["argv"]
		if search:
			cmd = ["$ " + " ".join(args[:-1]), "  " + ("'" + args[-1] + "'" if "*" in args[-1] else args[-1])]
		else:
			cmd = ["$ " + " ".join(args[:2]), "  " + " ".join(args[2:-len(TARGETS)]), '  "${targets[@]}"']
		for n, line in enumerate(cmd):
			text(left, 427 + n * 30, line, 18, accent, "mono")
		visible = [name for stamp, name in run["rows"] if stamp <= now]
		for n, item in enumerate(visible[-4:]):
			text(left, 531 + 26*n, item, 19, INK, "mono")
		if not visible and now >= 0:
			text(left, 531, "Searching" if search else "Resolving", 20, MUTED, "mono")
			if (now // 350000) % 2 == 0:
				draw.rectangle((left + 122, 522, left + 132, 540), fill=accent)
		draw.line((left, 636, left + 388, 636), fill=RULE, width=2)
		state = "Ready" if now < 0 else "Complete" if done else "Running"
		if search and state == "Running":
			state = f"Search {current+1} of 3"
		text(left, 669, state, 22, accent if done else MUTED)
		count = sum(stamp <= now for r in batch for stamp, _ in r["rows"])
		noun = "name" if search else "action"
		progress = f"{count} {noun}" + ("" if count == 1 else "s")
		text(x + 412, 669, progress, 21, INK, "mono", "rm")
	footer = "Identical package names for all three searches" if search else "Identical new package versions across all three plans"
	text(46, 757, footer if now >= duration else "Separate warm runs aligned at process launch", 24)
	text(1394, 757, "Portage   /   pkgcore   /   Arise", 20, MUTED, "mono", "rm")
	return im


def render(path, preview=False):
	data = json.loads(path.read_text())
	verify(data["workload"], data["runs"])
	duration = max(batch[-1]["end_us"] for batch in data["runs"].values())
	poster = frame(data, duration, duration)
	poster.save(path.with_suffix(".png"), optimize=True)
	if preview:
		return
	command = ["ffmpeg", "-loglevel", "error", "-y", "-f", "rawvideo", "-pix_fmt", "rgb24",
		"-s", "1440x810", "-r", str(FPS), "-i", "-", "-an", "-c:v", "libx264",
		"-preset", "medium", "-threads", "3", "-crf", "16", "-pix_fmt", "yuv420p",
		"-metadata", "comment=sha256:" + hashlib.sha256(path.read_bytes()).hexdigest(),
		"-movflags", "+faststart", str(path.with_suffix(".mp4"))]
	# Hold the opening and closing frames for reading. No holds inside a run.
	with subprocess.Popen(command, stdin=subprocess.PIPE) as encoder:
		opening, closing = frame(data, -1, duration).tobytes(), poster.tobytes()
		for _ in range(FPS):
			encoder.stdin.write(opening)
		for n in range(math.ceil(duration * FPS / 1e6)):
			encoder.stdin.write(frame(data, n * 1000000 // FPS, duration).tobytes())
		for _ in range(3 * FPS):
			encoder.stdin.write(closing)
	if encoder.returncode:
		raise subprocess.CalledProcessError(encoder.returncode, command)


if __name__ == "__main__":
	render(Path(sys.argv[1]), "--preview" in sys.argv[2:])
