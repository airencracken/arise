package resolve

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkRetainedDependencyCheck(b *testing.B) {
	for _, size := range []int{1, 70, 500} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			changed := make(map[string]bool, size)
			for i := 0; i < size; i++ {
				changed[fmt.Sprintf("dev-libs/package-%dx", i)] = true
			}
			raw := strings.Repeat("|| ( >=dev-libs/protobuf-25:0= dev-python/requests[ssl] ) ", 12)
			vi := &VersionInfo{InstalledRdepend: raw, Depend: raw}
			names := indexTransactionNames(changed)
			b.ReportAllocs()
			for b.Loop() {
				if versionDependenciesMentionTransaction(vi, names, nil) {
					b.Fatal("unrelated dependencies matched")
				}
			}
		})
	}
}

func FuzzTransactionNames(f *testing.F) {
	f.Add(">=dev-libs/openssl-3:0=[ssl] || ( a/b c/d )")
	f.Add("!sys-apps/portage:0 /dev-libs/foo-bar/123")
	f.Add("///a/b/!x/y")
	f.Fuzz(func(t *testing.T, raw string) {
		changed := map[string]bool{"dev-libs/openssl": true, "sys-apps/portage": true, "a/b": true, "dev-libs/foo": true, "x/y": true}
		want := false
		for cp := range changed {
			want = want || strings.Contains(raw, cp)
		}
		if indexTransactionNames(changed).matches(raw) != want {
			t.Fatalf("transaction filter disagreed for %q", raw)
		}
	})
}
