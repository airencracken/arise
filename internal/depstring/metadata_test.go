package depstring

import "testing"

func TestLicenseNames(t *testing.T) {
	domain := map[string]bool{"a": true}
	names, err := LicenseNames("MIT || ( a? ( BSD ) !a? ( MIT ISC ) )", domain)
	if err != nil || len(names) != 3 || names[0] != "MIT" || names[1] != "BSD" || names[2] != "ISC" {
		t.Fatalf("%v: %v", names, err)
	}
	for _, bad := range []string{"MIT b? ( ISC )", "BSD a? ( ../bad )", "MIT || ( BSD"} {
		if got, err := LicenseNames(bad, domain); err == nil || got != nil {
			t.Errorf("partial names for %q: %v, %v", bad, got, err)
		}
	}
}

// PMS 8.2 distinguishes an empty declaration, an empty literal group,
// and a valid group whose children are all disabled.
func TestPMSGroupSyntax(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			domain := map[string]bool{"a": true}
			for _, field := range []string{"DEPEND", "LICENSE", "REQUIRED_USE", "RESTRICT", "PROPERTIES", "SRC_URI"} {
				check := func(expr string, want bool) {
					t.Helper()
					var err error
					switch field {
					case "DEPEND":
						_, _, err = ParseSourceDependencies(expr, api, false)
					case "REQUIRED_USE":
						_, err = ParseRequiredUseFor(expr, domain)
					default:
						fields := map[string]string{field: expr}
						err = ValidateMetadata(domain, api, fields["LICENSE"], fields["RESTRICT"], fields["PROPERTIES"], fields["SRC_URI"], fields["HOMEPAGE"])
					}
					if (err == nil) != want {
						t.Errorf("%s %q: want valid=%v, got %v", field, expr, want, err)
					}
				}
				leaf := "a"
				if field == "DEPEND" {
					leaf = "cat/a"
				}
				check("", true)
				check("!a?\t(\n( "+leaf+" )\t)", true)
				for _, op := range []string{"a?", "||", "^^", "??"} {
					allowed := op == "a?" || field == "REQUIRED_USE" || op == "||" && (field == "LICENSE" || field == "DEPEND")
					check(op+" ( a? ( "+leaf+" ) )", allowed)
					check(op+" ( )", false)
					check(op+"( "+leaf+" )", false)
					check(op+" ( "+leaf+")", false)
					check(op+" ( "+leaf+" )"+leaf, false)
				}
				check("( )", false)
				if field == "SRC_URI" {
					// In SRC_URI, ")(" can be a single flat filename.
					check("( a )( a )", true)
					check("( https://example.org/file(1) )", true)
				} else {
					check("( "+leaf+" )( "+leaf+" )", false)
				}
			}
		})
	}
}
