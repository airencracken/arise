package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

func browseAlternatives() (browseList, error) {
	p := browseList{title: "SYSTEM SELECTIONS", summary: "Filesystem evidence only. No modules or target programs run."}
	root, err := os.OpenRoot(commandStatePath("/"))
	if err != nil {
		return p, err
	}
	defer root.Close()
	for _, s := range []struct{ name, link, dir, prefix string }{
		{"Kernel sources", "usr/src/linux", "usr/src", "linux-"},
		{"Rust", "usr/bin/rustc", "etc/env.d/rust", "provider-"},
		{"Java", "etc/java-config-2/current-system-vm", "usr/lib/jvm", ""},
		{"GCC", "usr/bin/gcc", "etc/env.d/gcc", ""},
		{"Python", "usr/bin/python", "usr/bin", "python3."},
	} {
		dest, err := root.Readlink(s.link)
		tag := "link"
		if err != nil {
			tag = "unknown"
			dest = "No selection link detected at this path"
		}
		text := "# Link\n/" + s.link + "\n" + dest + "\n\n# Related entries\n"
		var related []string
		entries, err := fs.ReadDir(root.FS(), s.dir)
		if err != nil {
			text += err.Error()
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), s.prefix) {
				related = append(related, "/"+s.dir+"/"+e.Name())
				text += "/" + s.dir + "/" + e.Name() + "\n"
			}
		}
		p.add(s.name, tag, text, map[string]any{"path": "/" + s.link, "target": dest, "entries": related})
	}
	for _, item := range []struct{ name, key, tools string }{
		{"Editor", "EDITOR", "nano emacs ex mg vi vim nvim xemacs"},
		{"Pager", "PAGER", "less more most"},
	} {
		path := "etc/env.d/99" + strings.ToLower(item.key)
		value, err := envSelection(root, path, item.key)
		tag := "env.d"
		if err != nil {
			tag = "unknown"
			value = err.Error()
		}
		text := "# /" + path + "\n" + value + "\n\n# Installed commands\n"
		var tools []string
		for _, tool := range strings.Fields(item.tools) {
			for _, dir := range []string{"usr/bin/", "bin/"} {
				if info, err := root.Stat(dir + tool); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
					tools = append(tools, "/"+dir+tool)
					text += "/" + dir + tool + "\n"
					break
				}
			}
		}
		p.add(item.name, tag, text, map[string]any{"path": "/" + path, "assignment": value, "commands": tools})
	}
	return p, nil
}

// Show the stored assignment literally. Never source an env.d file.
func envSelection(root *os.Root, path, key string) (string, error) {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 32768 {
		return "", fmt.Errorf("expected a small regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil {
		return "", err
	}
	if len(data) > 32768 {
		return "", fmt.Errorf("file grew during review")
	}
	var value string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, key+"=") {
			value = line
		}
	}
	if value == "" {
		return "", fmt.Errorf("no %s assignment", key)
	}
	return value, nil
}
