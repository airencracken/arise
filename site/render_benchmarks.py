"""Render recorded Bash output with pyte, Pillow, fontconfig, and FFmpeg."""
from functools import cache
from itertools import groupby
from pathlib import Path
import subprocess

import pyte
from PIL import Image, ImageDraw, ImageFont

from record_benchmarks import COLUMNS, FPS, HOLD, ROWS, chapter_frames, recording_digest, recordings

SIZE = (1440, 864)
PALETTE = {
	"default": "#e3ecf0", "black": "#151e25", "blue": "#95bdfa",
	"cyan": "#7adfdf", "green": "#99d99e", "red": "#ff8c7a",
	"brown": "#ffcc73", "magenta": "#dfafff", "white": "#ffffff",
}


@cache
def font(bold):
	face = "DejaVu Sans Mono" + (":style=Bold" if bold else "")
	path = subprocess.check_output(["fc-match", "-f", "%{file}", face], text=True)
	return ImageFont.truetype(path, 23)


def frame(screen, title, chapter):
	image = Image.new("RGB", SIZE, "#101b22")
	draw = ImageDraw.Draw(image)
	draw.rectangle((0, 0, SIZE[0], 68), fill="#1e303a")
	draw.text((44, 33), title, font=font(True), fill="#ffffff", anchor="lm")
	draw.text((1396, 33), chapter, font=font(False), fill="#b8ced9", anchor="rm")
	for y in range(ROWS):
		row = screen.buffer[y]
		x = 0
		for (color, bold), cells in groupby((row[i] for i in range(COLUMNS)), lambda c: (c.fg, c.bold)):
			text = "".join(c.data for c in cells)
			if text.strip():
				draw.text((48 + x*14, 101 + 29*y), text, font=font(bold),
					fill=PALETTE.get(color, PALETTE["default"]), anchor="lm")
			x += len(text)
	if not screen.cursor.hidden:
		x, y = 48 + screen.cursor.x*14, 112 + screen.cursor.y*29
		draw.rectangle((x, y, x+12, y+2), fill="#ff895d")
	return image


def frames(events, version, chapter, poster):
	trigger = {"World preview": "Invalid atom", "Partial world plan": "  Partial @world",
		"Metadata repair": "No invalid records", "Interrupted install": "arise: cannot resume"}.get(chapter, "real  ")
	screen = pyte.Screen(COLUMNS, ROWS)
	terminal = pyte.Stream(screen)
	i = 0
	pixels = None
	for n in range(chapter_frames(events) - HOLD):
		previous = i
		while i < len(events) and events[i][0]*FPS <= n*1000000:
			terminal.feed(events[i][1])
			i += 1
		if i != previous or pixels is None:
			image = frame(screen, version, chapter)
			pixels = image.tobytes()
			if poster and any(line.startswith(trigger) for line in screen.display):
				image.save(poster, optimize=True)
				poster = None
		yield pixels
	# Give the final screen time to be read before changing roots or ending.
	for _ in range(HOLD):
		yield pixels


def render(folder, only=None):
	for key, version, sessions, _ in recordings(folder):
		if only and key != only:
			continue
		chapters = ("Package searches", "Pretend plan")
		if len(sessions) == 1:
			chapters = ({"recovery": "World preview", "world": "Partial world plan",
				"repair": "Metadata repair"}.get(key, "Interrupted install"),)
		command = ["ffmpeg", "-loglevel", "error", "-y", "-f", "rawvideo", "-pix_fmt", "rgb24",
			"-s", "1440x864", "-r", str(FPS), "-i", "-", "-an", "-c:v", "libx264",
			"-preset", "veryfast", "-threads", "4", "-crf", "15", "-pix_fmt", "yuv420p",
			"-metadata", "comment=sha256:" + recording_digest(version, sessions),
			"-movflags", "+faststart", str(folder / f"{key}.mp4")]
		with subprocess.Popen(command, stdin=subprocess.PIPE) as encoder:
			for events, chapter, poster in zip(sessions, chapters,
					(folder / f"{key}.png", None)):
				for pixels in frames(events, version, chapter, poster):
					encoder.stdin.write(pixels)
		if encoder.returncode:
			raise subprocess.CalledProcessError(encoder.returncode, command)


if __name__ == "__main__":
	render(Path(__file__).parent / "assets/replays")
