// Command arise-pms-adapter answers Gentooling's portable PMS tests.
// Profile cases use disposable fixtures and never load host configuration.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/eclass"
	"github.com/airencracken/arise/internal/resolve"
)

type request struct {
	ID   int      `json:"id"`
	EAPI string   `json:"eapi"`
	Op   string   `json:"op"`
	Args []string `json:"args"`
}

type response struct {
	ID  int    `json:"id"`
	Got string `json:"got"`
}

func flagSet(raw string) map[string]bool {
	flags := make(map[string]bool)
	for name := range strings.FieldsSeq(raw) {
		flags[name] = true
	}
	return flags
}

func evaluate(r request) (string, error) {
	if r.ID < 1 || !eapi.Lookup(r.EAPI).Executable {
		return "", fmt.Errorf("unsupported case %d EAPI %q", r.ID, r.EAPI)
	}
	if r.Op == "profile-policy" {
		return policyAnswer(r)
	}
	arity := 1
	switch r.Op {
	case "compare", "match", "slot-match", "required-use-syntax", "license-syntax":
		arity = 2
	case "required-use", "license-files":
		arity = 3
	case "use-match", "license-match":
		arity = 4
	}
	if len(r.Args) != arity {
		return "", fmt.Errorf("%s needs %d arguments", r.Op, arity)
	}
	s := r.Args[0]
	var valid bool
	switch r.Op {
	case "required-use", "required-use-syntax":
		node, err := depstring.ParseRequiredUseFor(s, flagSet(r.Args[1]))
		if r.Op == "required-use-syntax" {
			return strconv.FormatBool(err == nil), nil
		}
		if err != nil {
			return "invalid", nil
		}
		valid = depstring.RequiredUseSatisfied(node, flagSet(r.Args[2]))
	case "license-files":
		names, err := depstring.LicenseNames(s, flagSet(r.Args[1]))
		if err != nil {
			return "invalid", nil
		}
		files := flagSet(r.Args[2])
		for _, name := range names {
			if !files[name] {
				return "false", nil
			}
		}
		return "true", nil
	case "license-match", "license-syntax":
		_, err := depstring.ParseLicenseFor(s, flagSet(r.Args[1]))
		if r.Op == "license-syntax" {
			return strconv.FormatBool(err == nil), nil
		}
		if err != nil {
			return "invalid", nil
		}
		// A portable case supplies an explicit set, even when it is empty.
		valid = resolve.LicenseExpressionAccepted(s, append([]string{"-*"}, strings.Fields(r.Args[3])...), flagSet(r.Args[2]))
	case "source-atom":
		// SourceDependencies accepts entire expressions. Also require
		// precisely one atom, without blockers or grouping.
		_, parseErr := atom.ParsePackageAtom(s)
		_, _, sourceErr := depstring.ParseSourceDependencies(s, r.EAPI, false)
		valid = parseErr == nil && sourceErr == nil
	case "slot-match", "use-match":
		a, err := atom.ParsePackageAtom(s)
		if err != nil {
			return "", err
		}
		candidate, err := atom.ParseVersion("1")
		if err != nil {
			return "", err
		}
		slot, subslot := "0", ""
		var declared, enabled, caller map[string]bool
		if r.Op == "slot-match" {
			if err := atom.ValidateSlot(r.Args[1]); err != nil {
				return "", err
			}
			slot, subslot, _ = strings.Cut(r.Args[1], "/")
		} else {
			declared, enabled, caller = flagSet(r.Args[1]), flagSet(r.Args[2]), flagSet(r.Args[3])
		}
		valid = a.CP() == "cat/pkg" && a.MatchesProvider(candidate, slot, subslot, "") && atom.UseDependenciesMatch(a.UseFlags, enabled, declared, caller)
	case "slot":
		valid = !strings.Contains(s, "/") && atom.ValidateSlot(s) == nil
	case "category", "eapi":
		// EAPI names have the same alphabet
		// and initial character restriction as category names.
		valid = atom.ValidCategoryName(s)
	case "package":
		_, v, err := atom.SplitPF(s)
		valid = err == nil && v == ""
	case "use":
		valid = depstring.ValidUseName(s)
	case "repository":
		valid = atom.ValidRepositoryName(s)
	case "eclass":
		valid = eclass.ValidName(s)
	case "license":
		valid = depstring.ValidLicenseName(s)
	case "keyword":
		valid = depstring.ValidKeywordName(s)
	case "version":
		_, err := atom.ParseVersion(s)
		valid = err == nil
	case "cpv":
		_, _, v, err := atom.SplitCPV(s)
		valid = err == nil && v != ""
	case "compare", "match":
		right, err := atom.ParseVersion(r.Args[1])
		if err != nil {
			return "", err
		}
		if r.Op == "compare" {
			left, err := atom.ParseVersion(s)
			if err != nil {
				return "", err
			}
			return strconv.Itoa(left.Compare(right)), nil
		}
		a, err := atom.ParsePackageAtom(s)
		if err != nil {
			return "", err
		}
		valid = a.CP() == "cat/pkg" && a.MatchesVersion(right)
	default:
		return "", fmt.Errorf("unknown PMS operation %q", r.Op)
	}
	return strconv.FormatBool(valid), nil
}

func run(input io.Reader, output io.Writer) error {
	d, e := json.NewDecoder(input), json.NewEncoder(output)
	d.DisallowUnknownFields()
	for {
		var r request
		if err := d.Decode(&r); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		got, err := evaluate(r)
		if err != nil {
			return err
		}
		if err := e.Encode(response{r.ID, got}); err != nil {
			return err
		}
	}
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
