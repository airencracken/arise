// Command arise-pms-adapter answers Gentooling's portable identity tests.
// It never opens a repository, index or installed package database.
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

func evaluate(r request) (string, error) {
	if r.ID < 1 || !eapi.Lookup(r.EAPI).Executable {
		return "", fmt.Errorf("unsupported case %d EAPI %q", r.ID, r.EAPI)
	}
	arity := 1
	if r.Op == "compare" || r.Op == "match" {
		arity = 2
	}
	if len(r.Args) != arity {
		return "", fmt.Errorf("%s needs %d arguments", r.Op, arity)
	}
	s := r.Args[0]
	var valid bool
	switch r.Op {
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
