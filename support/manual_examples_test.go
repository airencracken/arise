package support

import (
	"os"
	"strings"
	"testing"
)

func TestManualExamplesUseCurrentCLI(t *testing.T) {
	for _, file := range []string{"../arise.1", "../arise.texi"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.NewReplacer(`\-`, "-", "@@", "@").Replace(string(raw))
		for _, line := range []string{
			"arise installed --owner /usr/bin/python3",
			"arise config show",
			"arise dispatch-conf --editor vim --merge-tool 'vim -d'",
			"install.show-estimates = true",
			"install.smart-jobs = true",
			"dispatch-conf.editor = vim",
			"dispatch-conf.merge-tool = vimdiff",
			"output.color = auto",
			"output.progress = plain",
			"rescue.effort = auto",
			"arise --json config show history.format",
			"arise --pretend --update --deep --newuse @world",
			"arise --ask install app-editors/vim",
			"arise --pretend --resume",
			"ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor rescue",
			"arise --pretend --jobs=2 --compiler-jobs=8 --update @world",
		} {
			if !strings.Contains(text, line) {
				t.Errorf("%s missing %q", file, line)
			}
		}
		for _, stale := range []string{"arise --pretend update", "arise update @world", "go build -ldflags"} {
			if strings.Contains(text, stale) {
				t.Errorf("%s still contains %q", file, stale)
			}
		}
	}
}
