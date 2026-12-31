// Package contents parses Portage VDB CONTENTS records without splitting paths on spaces.
package contents

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

type Entry struct {
	Type       string // "obj", "dir", "sym"
	Path       string
	MD5        string
	LinkTarget string
	Mtime      int64
}

func ParseLine(line string) (Entry, bool) {
	invalid := func() (Entry, bool) { return Entry{}, false }
	line = strings.TrimLeft(strings.TrimSuffix(line, "\r"), " \t")
	if line == "" {
		return invalid()
	}
	typeEnd := strings.IndexByte(line, ' ')
	if typeEnd < 1 || strings.ContainsRune(line, '\x00') {
		return invalid()
	}
	e := Entry{Type: line[:typeEnd]}
	body := strings.TrimLeft(line[typeEnd+1:], " \t")
	switch e.Type {
	case "obj":
		body = strings.TrimRight(body, " \t")
		mtimeAt := strings.LastIndexByte(body, ' ')
		if mtimeAt < 1 {
			return invalid()
		}
		var err error
		e.Mtime, err = strconv.ParseInt(strings.TrimSpace(body[mtimeAt+1:]), 10, 64)
		if err != nil {
			return invalid()
		}
		pathAndMD5 := body[:mtimeAt]
		md5At := strings.LastIndexByte(pathAndMD5, ' ')
		if md5At < 1 {
			return invalid()
		}
		e.Path = pathAndMD5[:md5At]
		e.MD5 = strings.TrimSpace(pathAndMD5[md5At+1:])
	case "sym":
		arrow := strings.Index(body, " -> ")
		if arrow < 1 {
			return invalid()
		}
		e.Path = body[:arrow]
		tail := strings.TrimRight(body[arrow+4:], " \t")
		mtimeAt := strings.LastIndexByte(tail, ' ')
		if mtimeAt < 1 {
			return invalid()
		}

		var err error
		e.Mtime, err = strconv.ParseInt(strings.TrimSpace(tail[mtimeAt+1:]), 10, 64)
		if err != nil {
			return invalid()
		}
		e.LinkTarget = tail[:mtimeAt]
		if digestAt := strings.LastIndexByte(e.LinkTarget, ' '); digestAt >= 0 {
			digest := e.LinkTarget[digestAt+1:]
			if ValidDigest(digest) {
				e.LinkTarget = e.LinkTarget[:digestAt]
			}
		}
	case "dir", "fif", "dev":
		e.Path = body
	default:
		return invalid()
	}
	if !filepath.IsAbs(e.Path) || e.Type == "obj" && e.MD5 == "" || (e.Type == "sym" && e.LinkTarget == "") {
		return invalid()
	}

	return e, true
}

func Parse(text string) ([]Entry, error) {
	var entries []Entry
	err := Walk(text, func(e Entry) { entries = append(entries, e) })
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// Walk validates each record in order without building a second inventory.
// Callers must discard accumulated results if a later line is invalid.
func Walk(text string, visit func(Entry)) error {
	n := 0
	for line := range strings.SplitSeq(text, "\n") {
		n++
		if strings.TrimSpace(line) == "" {
			continue
		}
		e, ok := ParseLine(line)
		if !ok {
			return fmt.Errorf("invalid CONTENTS record at line %d: %q", n, line)
		}
		visit(e)
	}
	return nil
}

func ValidDigest(s string) bool {
	if len(s) != md5.Size*2 {
		return false
	}
	var digest [md5.Size]byte
	_, err := hex.Decode(digest[:], []byte(s))
	return err == nil
}

// InPrefix returns an inspection copy with paths relative to EROOT. Only
// directory records for the prefix and its ancestors may be skipped. Never
// rewrite the installed VDB, symlink targets, or unrelated path fragments.
func InPrefix(text, prefix string) (string, error) {
	if prefix == "" {
		return text, nil
	}
	var out strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		e, ok := ParseLine(line)
		if !ok || e.Path != filepath.Clean(e.Path) {
			return "", fmt.Errorf("invalid CONTENTS path in EPREFIX %q", prefix)
		}
		if e.Type == "dir" && (e.Path == "/" || e.Path == prefix || strings.HasPrefix(prefix, e.Path+"/")) {
			continue
		}
		if !strings.HasPrefix(e.Path, prefix+"/") {
			return "", fmt.Errorf("recorded path %q outside EPREFIX %q", e.Path, prefix)
		}
		out.WriteString(e.Type)
		out.WriteByte(' ')
		out.WriteString(line[strings.IndexByte(line, '/')+len(prefix):])
		out.WriteByte('\n')
	}
	return out.String(), nil
}
