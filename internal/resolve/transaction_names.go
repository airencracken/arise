package resolve

import "strings"

type transactionName struct {
	cp    string
	slash int
}

// Every category/package contains a slash. Use the bytes around that
// separator to find candidates in one scan of a dependency field. Always
// check the full name, since unrelated packages can share a bucket.
type transactionNames struct {
	buckets [256][]transactionName
	short   []string
}

func indexTransactionNames(changed map[string]bool) *transactionNames {
	if len(changed) == 0 {
		return nil
	}
	var names transactionNames
	for cp := range changed {
		i := strings.IndexByte(cp, '/')
		if i <= 0 || i+2 >= len(cp) {
			names.short = append(names.short, cp)
			continue
		}
		key := transactionBucket(cp, i)
		names.buckets[key] = append(names.buckets[key], transactionName{cp, i})
	}
	return &names
}

func transactionBucket(s string, slash int) byte {
	return s[slash-1]*31 + s[slash+1]*17 + s[slash+2]
}

func (names *transactionNames) matches(raw string) bool {
	for _, cp := range names.short {
		if strings.Contains(raw, cp) {
			return true
		}
	}
	for offset := 1; offset+2 < len(raw); {
		n := strings.IndexByte(raw[offset:], '/')
		if n < 0 {
			return false
		}
		i := offset + n
		if i+2 >= len(raw) {
			return false
		}
		for _, name := range names.buckets[transactionBucket(raw, i)] {
			// Keep the conservative substring check for versioned atoms,
			// blockers, slot operators and unparseable installed metadata.
			if i >= name.slash && strings.HasPrefix(raw[i-name.slash:], name.cp) {
				return true
			}
		}
		offset = i + 1
	}
	return false
}
