package recovery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/thekfjie/cmcc-notify/server/internal/config"
)

func TestRecoveryPreservesWebStateAndRequiredSecrets(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(root, "live")
	pack := filepath.Join(root, "pack")
	configPath := filepath.Join(live, "config.yaml")
	state := filepath.Join(live, "data", "state.yaml")
	token := filepath.Join(live, "secrets", "token")
	channel := filepath.Join(live, "secrets", "channel")
	retired := filepath.Join(live, "secrets", "retired")
	environment := filepath.Join(live, "service.env")
	unit := filepath.Join(live, "cmcc-notify.service")
	write := func(filename, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(token, "not-a-real-token\n")
	write(channel, "ak_test_channel\n")
	write(retired, "old\n")
	write(environment, "TZ=UTC\n")
	write(unit, "[Service]\n")
	write(configPath, fmt.Sprintf("auth_token_file: %q\nstate_file: %q\naccounts:\n  - name: retired\n    api_key_file: %q\n",
		token, state, retired))
	write(state, fmt.Sprintf("accounts:\n  - name: live\n    enabled: true\n    api_key_file: %q\ngroups:\n  - name: alerts\n    channels: [live]\n", channel))
	var body bytes.Buffer
	run := func(arguments ...string) error {
		t.Helper()
		body.Reset()
		return Run(arguments, &body, io.Discard)
	}
	if err := run("export", "-config", configPath, "-output", pack, "-unit", unit, "-environment-file", environment); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body.Bytes(), []byte("ak_test_channel")) {
		t.Fatal("export response contains channel secret")
	}
	var m manifest
	if err := json.Unmarshal(body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 6 {
		t.Fatalf("expected exactly six files, got %d", len(m.Files))
	}
	if err := run("verify", "-output", pack); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(live, filepath.Join(root, "previous")); err != nil {
		t.Fatal(err)
	}
	for _, file := range m.Files {
		if file.Source == retired {
			t.Fatal("inactive base account was packed")
		}
		data, err := os.ReadFile(filepath.Join(pack, filepath.FromSlash(file.Path)))
		if err != nil {
			t.Fatal(err)
		}
		write(file.Source, string(data))
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Accounts) != 1 || cfg.Accounts[0].Name != "live" || len(cfg.Groups) != 1 || cfg.Groups[0].Channels[0] != "live" {
		t.Fatal("restored configuration did not load the saved channel and group")
	}
	write(filepath.Join(pack, "data", "state.yaml"), "{}\n")
	if err := run("verify", "-output", pack); err == nil {
		t.Fatal("altered state passed verification")
	}
}
