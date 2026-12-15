package main

import (
	"context"
	"encoding/json/v2"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestStartupLogIsSafe(t *testing.T) {
	if os.Getenv("SHOP_TEST_INVALID_CATALOG") == "1" {
		main()
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStartupLogIsSafe$")
	const secret = "SYNTHETIC-CANARY"
	cmd.Env = []string{
		"SHOP_TEST_INVALID_CATALOG=1", "APP_ENV=local", "SERVICE_VERSION=v1-test",
		"GOCOVERDIR=" + t.TempDir(),
		"DATABASE_URL=postgres://demo:" + secret + "@127.0.0.1/catalog?pool_max_conns=" + secret,
	}
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatal("expected exit 1 on startup error")
	}
	var record map[string]string
	if strings.Contains(string(out), secret) || json.Unmarshal(out, &record) != nil ||
		record["service"] != "catalog" || record["version"] != "v1-test" || record["level"] != "ERROR" || record["msg"] != "database startup failed" {
		t.Fatal("expected a safe, structured database startup error")
	}
}
