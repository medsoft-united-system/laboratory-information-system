package tests

import (
	"bytes"
	"context"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"laboratory-information-system/lis/internal/infrastructure/db"
	"laboratory-information-system/lis/internal/infrastructure/hisauth"
	"laboratory-information-system/lis/internal/infrastructure/secrets"
	"laboratory-information-system/lis/internal/integration"
)

// The helper runs in a separate OS process with its own pool, service and memory.
func TestRefreshProcessHelper(t *testing.T) {
	if os.Getenv("LIS_REFRESH_HELPER") != "1" {
		t.Skip("subprocess helper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := db.Open(ctx, os.Getenv("LIS_HELPER_DSN"))
	if err != nil {
		t.Fatal("helper database unavailable")
	}
	defer store.Close()
	ca, err := os.ReadFile(os.Getenv("LIS_HELPER_CA"))
	if err != nil {
		t.Fatal(err)
	}
	auth, err := hisauth.New(ca)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := secrets.Load(os.Getenv("LIS_HELPER_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	service := integration.NewService(store.Connections(), cipher, auth)
	snapshot, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(os.Getenv("LIS_HELPER_READY"), []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err = os.Stat(os.Getenv("LIS_HELPER_START")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("helper start timed out")
		case <-time.After(10 * time.Millisecond):
		}
	}
	access, err := service.Access(ctx, snapshot)
	if err != nil || access != accessSecret {
		t.Fatal("helper did not acquire access")
	}
}
func TestRefreshAcrossIndependentProcesses(t *testing.T) {
	s := newSystem(t, buildLIS(t), "success")
	// Finish the HTTP setup and stop the app; only the two independent helpers compete.
	s.stop()
	s.exec("UPDATE " + s.schema + ".integration_connections SET access_expires_at=now()-interval '1 minute'")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.his.server.Certificate().Raw})
	caPath := filepath.Join(s.folder, "refresh-ca.pem")
	if err := os.WriteFile(caPath, ca, 0600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := filepath.Join(s.folder, "start")
	type child struct {
		command *exec.Cmd
		output  bytes.Buffer
		ready   string
		waited  bool
	}
	children := []*child{}
	defer func() {
		for _, c := range children {
			if !c.waited {
				c.command.Process.Kill()
				c.command.Wait()
			}
		}
	}()
	for i := 0; i < 2; i++ {
		c := &child{ready: filepath.Join(s.folder, []string{"ready-first", "ready-second"}[i])}
		c.command = exec.CommandContext(ctx, executable, "-test.run=^TestRefreshProcessHelper$", "-test.timeout=18s")
		c.command.Env = append(cleanEnv(), "LIS_REFRESH_HELPER=1", "LIS_HELPER_DSN="+s.dsn, "LIS_HELPER_CA="+caPath, "LIS_HELPER_KEY="+filepath.Join(s.folder, "master.key"), "LIS_HELPER_READY="+c.ready, "LIS_HELPER_START="+start)
		c.command.Stdout = &c.output
		c.command.Stderr = &c.output
		if err = c.command.Start(); err != nil {
			t.Fatal(err)
		}
		children = append(children, c)
	}

	for _, c := range children {
		for {
			if _, err = os.Stat(c.ready); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("refresh helper startup timed out")
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	if err = os.WriteFile(start, []byte("start"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range children {
		err = c.command.Wait()
		c.waited = true
		assertNoSecrets(t, c.output.String())
		if err != nil {
			t.Fatal("refresh helper failed")
		}
	}
	if s.his.refreshes.Load() != 1 {
		t.Fatalf("refresh requests across two processes: %d", s.his.refreshes.Load())
	}
}
