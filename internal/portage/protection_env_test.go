package portage

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestGeneratedProtection(t *testing.T) {
	config, base, _ := profileInspectionFixture(t)
	target := t.TempDir()
	prefix := "/opt/test prefix"
	etc := filepath.Join(target, prefix, "etc")
	if err := os.MkdirAll(etc, 0755); err != nil {
		t.Fatal(err)
	}
	// Neither the build host nor PORTAGE_CONFIGROOT supplies target policy.
	writeProfileFixture(t, filepath.Join(filepath.Dir(config), "profile.env"), "export CONFIG_PROTECT='/wrong'\n")
	writeProfileFixture(t, filepath.Join(base, "make.defaults"), "CONFIG_PROTECT=\"/etc -/remove\"\nCONFIG_PROTECT_MASK=\"/etc/default\"\n")
	writeProfileFixture(t, filepath.Join(config, "make.conf"), "CONFIG_PROTECT=\"/custom\"\nCONFIG_PROTECT_MASK=\"-/etc/skip /etc/user\"\n")
	path := filepath.Join(etc, "profile.env")
	sentinel := filepath.Join(target, "unexpected")
	writeProfileFixture(t, path, "export ARCH=invalid\nexport USE='wrong'\ntouch "+sentinel+"\nexport CONFIG_PROTECT='/var/bind /remove'\nexport CONFIG_PROTECT_MASK=\"/etc/skip /etc/generated\"\n")
	env := []string{"ROOT=" + target, "EPREFIX=" + prefix, "CONFIG_PROTECT=/host", "CONFIG_PROTECT_MASK=/etc"}
	check := func(protect, mask string) {
		t.Helper()
		cfg, err := LoadEffectiveConfigWithEnvironment(config, env)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.MakeConf["CONFIG_PROTECT"]; got != protect {
			t.Errorf("protect %q want %q", got, protect)
		}
		if got := cfg.MakeConf["CONFIG_PROTECT_MASK"]; got != mask {
			t.Errorf("mask %q want %q", got, mask)
		}
		if cfg.MakeConf["ARCH"] == "invalid" || strings.Contains(cfg.MakeConf["USE"], "wrong") {
			t.Error("imported unrelated exports")
		}
		if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
			t.Errorf("ran shell input: %v", err)
		}
	}
	check("/var/bind /etc /custom", "/etc/generated /etc/default /etc/user")
	writeProfileFixture(t, path, "export CONFIG_PROTECT='/srv'\n")
	check("/srv /etc /custom", "/etc/default /etc/user")
	writeProfileFixture(t, filepath.Join(config, "make.conf"), "CONFIG_PROTECT=\"-*\"\n")
	check("", "/etc/default")
}

func TestRescueProtectionEnvironment(t *testing.T) {
	etc := filepath.Join(t.TempDir(), "etc")
	config := filepath.Join(etc, "portage")
	if err := os.MkdirAll(config, 0755); err != nil {
		t.Fatal(err)
	}
	writeProfileFixture(t, filepath.Join(etc, "profile.env"), "export CONFIG_PROTECT='/etc /var/bind'\nexport CONFIG_PROTECT_MASK='/etc/env.d'\n")
	writeProfileFixture(t, filepath.Join(config, "make.conf"), "CONFIG_PROTECT=\"-/var/bind /srv\"\nCONFIG_PROTECT_MASK=\"/etc/generated\"\n")
	cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MakeConf["CONFIG_PROTECT"] != "/etc /srv" || cfg.MakeConf["CONFIG_PROTECT_MASK"] != "/etc/env.d /etc/generated" {
		t.Errorf("unexpected rescue policy %q %q", cfg.MakeConf["CONFIG_PROTECT"], cfg.MakeConf["CONFIG_PROTECT_MASK"])
	}
}

func TestUnsafeProtectionEnvironment(t *testing.T) {
	for _, mode := range []string{"symlink", "fifo", "directory", "oversize", "unterminated"} {
		t.Run(mode, func(t *testing.T) {
			config, _, _ := profileInspectionFixture(t)
			path := filepath.Join(filepath.Dir(config), "profile.env")
			var err error
			switch mode {
			case "symlink":
				err = os.Symlink(filepath.Join(config, "repos.conf"), path)
			case "fifo":
				err = syscall.Mkfifo(path, 0600)
			case "directory":
				err = os.Mkdir(path, 0755)
			case "oversize":
				writeProfileFixture(t, path, strings.Repeat("#", 1<<20+1))
			case "unterminated":
				writeProfileFixture(t, path, "export CONFIG_PROTECT_MASK='/etc\n")
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := LoadEffectiveConfigWithEnvironment(config, nil); err == nil || !strings.Contains(err.Error(), "profile.env") {
				t.Errorf("expected profile.env diagnostic, got %v", err)
			}
		})
	}
}
