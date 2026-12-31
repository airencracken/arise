package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/vdb"
)

type linkageRow struct{ owner, path, abi, soname, needed string }

// Only inspect target files. Never invoke ldd, a loader or a target binary.
func readLinkage(db *os.Root, cpv string) ([]linkageRow, error) {
	f, err := db.OpenFile(cpv+"/NEEDED.ELF.2", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return nil, fmt.Errorf("invalid linkage file for %s", cpv)
	}
	var rows []linkageRow
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 4096), 1<<20)
	for s.Scan() {
		if s.Text() == "" {
			continue
		}
		fields := strings.Split(s.Text(), ";")
		if len(fields) < 5 || fields[0] == "" || !filepath.IsAbs(fields[1]) || filepath.Clean(fields[1]) != fields[1] {
			return nil, fmt.Errorf("%s has malformed NEEDED.ELF.2 metadata", cpv)
		}
		abi := fields[0]
		if len(fields) > 5 && fields[5] != "" {
			abi += "/" + fields[5]
		}
		rows = append(rows, linkageRow{cpv, fields[1], abi, fields[2], fields[4]})
	}
	return rows, s.Err()
}

func elfEvidence(root *os.Root, path, abi string) error {
	f, err := root.OpenFile(strings.TrimPrefix(path, "/"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("not a regular ELF file")
	}
	if (strings.HasPrefix(path, "/usr/bin/") || strings.HasPrefix(path, "/bin/") || strings.HasPrefix(path, "/usr/sbin/") || strings.HasPrefix(path, "/sbin/")) && st.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("executable permission missing")
	}
	var h [52]byte
	if _, err := io.ReadFull(f, h[:]); err != nil || string(h[:4]) != "\x7fELF" || (h[4] != 1 && h[4] != 2) || h[4] == 2 && st.Size() < 64 || h[5] != 1 && h[5] != 2 {
		return fmt.Errorf("invalid or truncated ELF header")
	}
	machine, _, _ := strings.Cut(abi, "/")
	// Reject a differently sized or incompatible fallback on multilib hosts.
	switch machine {
	case "X86_64":
		if h[18] != 62 || h[19] != 0 || h[5] != 1 || (h[4] == 1) != strings.HasSuffix(abi, "x32") {
			return fmt.Errorf("ELF machine or class differs from %s", abi)
		}
	case "386":
		if h[18] != 3 || h[19] != 0 || h[4] != 1 || h[5] != 1 {
			return fmt.Errorf("ELF machine or class differs from %s", abi)
		}
	}
	return nil
}

func kernelSources(pkg vdb.Package) bool {
	return pkg.Category == "sys-kernel" && strings.HasSuffix(pkg.Package, "-sources")
}

// Standalone test objects in kernel trees are not runtime providers. Report
// their absence for manual review even when the original recipe is retired.
func kernelTestObject(pkg vdb.Package, row linkageRow) bool {
	if !kernelSources(pkg) || row.soname != "" || row.needed != "" {
		return false
	}
	path, ok := strings.CutPrefix(row.path, "/usr/src/linux-")
	if !ok {
		return false
	}
	version, rest, ok := strings.Cut(path, "/")
	return ok && version != "" && strings.HasPrefix(rest, "tools/testing/selftests/")
}

func (r *rescueReport) inspectLinkage(ctx context.Context, tree *os.Root, db string, pkgs []vdb.Package) error {
	records, err := os.OpenRoot(db)
	if err != nil {
		return err
	}
	defer records.Close()
	known := map[string]bool{}
	available := map[string]bool{}
	var consumers []linkageRow
	for _, pkg := range pkgs {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := readLinkage(records, pkg.CPV())
		if err != nil {
			r.Findings = append(r.Findings, rescueFinding{"linkage", pkg.CPV(), err.Error(), "arise doctor vdb"})
			continue
		}
		for _, row := range rows {
			if r.prefix != "" {
				if !strings.HasPrefix(row.path, r.prefix+"/") {
					r.Findings = append(r.Findings, rescueFinding{"vdb", pkg.CPV(), fmt.Sprintf("linkage path %q outside EPREFIX %q", row.path, r.prefix), "arise doctor vdb"})
					continue
				}
				row.path = strings.TrimPrefix(row.path, r.prefix)
			}
			key := row.abi + " " + row.soname
			if row.soname != "" {
				known[key] = true
			}
			if err := elfEvidence(tree, row.path, row.abi); err != nil {
				area := "elf"
				if os.IsPermission(err) {
					area = "unreadable"
				} else if os.IsNotExist(err) && kernelTestObject(pkg, row) {
					area = "kernel-source"
				}
				r.Findings = append(r.Findings, rescueFinding{area, pkg.CPV(), fmt.Sprintf("%s (%v)", row.path, err), "arise installed --check " + pkg.CP()})
				continue
			}
			if row.soname != "" {
				available[key] = true
			}
			if row.needed != "" {
				consumers = append(consumers, row)
			}
		}
	}
	for _, row := range consumers {
		for dep := range strings.SplitSeq(row.needed, ",") {
			name := strings.TrimSpace(dep)
			if name == "" {
				continue
			}
			key := row.abi + " " + name
			if !known[key] {
				known[key] = true
				if filepath.Base(name) == name {
					for _, dir := range []string{"/lib64/", "/usr/lib64/", "/lib/", "/usr/lib/", "/lib32/", "/usr/lib32/"} {
						if elfEvidence(tree, dir+name, row.abi) == nil {
							available[key] = true
							break
						}
					}
				}
			}
			if !available[key] {
				next := "arise --pretend revdep-rebuild"
				if r.prefix != "" {
					next = "arise installed --check =" + row.owner
				}
				r.Findings = append(r.Findings, rescueFinding{"linkage", row.owner, row.path + " needs " + name + " (" + row.abi + "). No usable provider found.", next})
			}
		}
	}
	return ctx.Err()
}

func runLinkageDoctor() int {
	root, err := os.OpenRoot(commandStatePath("/"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer root.Close()
	pkgs, issues, err := vdb.ScanWithIssues(commandContext, *vdbDir, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	r := rescueReport{prefix: targetPrefix(), Schema: 1, Records: len(pkgs), Findings: []rescueFinding{}}
	for _, issue := range issues {
		r.Findings = append(r.Findings, rescueFinding{"vdb", issue.Path, issue.Message, "arise doctor vdb"})
	}
	if err := r.inspectLinkage(commandContext, root, *vdbDir, pkgs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
			return 1
		}
	} else {
		fmt.Print(linkageSummary(r, *verbose))
	}
	if len(r.Findings) > 0 {
		return 1
	}
	return 0
}

func linkageSummary(r rescueReport, detail bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Library check  |  %s  |  %s\n", reportCount(r.Records, "package"), reportCount(len(r.Findings), "finding"))
	if len(r.Findings) == 0 {
		if r.Records == 0 {
			out.WriteString("No installed records found. Check ROOT and --vdb-dir.\n")
		} else {
			out.WriteString("No problems found in the recorded ELF dependencies.\n")
		}
	}
	order, groups := r.groupedFindings()
	if len(groups["vdb"]) > 0 {
		out.WriteString("Start with arise doctor vdb. Missing records can hide library providers.\n")
	}
	for _, key := range order {
		writeRescueGroup(&out, key, groups[key], detail)
	}
	if !detail && len(order) < len(r.Findings) {
		out.WriteString("\nShowing one example per group. Run arise --verbose doctor linkage for all files.\n")
	}
	return out.String()
}
