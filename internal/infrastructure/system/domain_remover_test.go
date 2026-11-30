package system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"atlas/internal/domain/entities"
	"atlas/internal/infrastructure/filesystem"
)

// seedDomainArtifacts writes a full provisioning footprint for a domain into the sandbox root:
// the systemd unit, the vhost (linked from sites-enabled), the TLS certificate and the folder.
func seedDomainArtifacts(t *testing.T, root, domain string) {
	t.Helper()

	dirs := []string{
		filepath.Join(root, "etc/systemd/system"),
		filepath.Join(root, "etc/nginx/sites-available"),
		filepath.Join(root, "etc/nginx/sites-enabled"),
		filepath.Join(root, "etc/letsencrypt/live", domain),
		filepath.Join(root, "var/www", domain, "public"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("failed to seed directory %s: %v", dir, err)
		}
	}

	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatalf("failed to seed file %s: %v", path, err)
		}
	}
	write(filepath.Join(root, "etc/systemd/system", domain+".service"))
	write(filepath.Join(root, "etc/nginx/sites-available", domain+".conf"))
	write(filepath.Join(root, "etc/letsencrypt/live", domain, "fullchain.pem"))
	write(filepath.Join(root, "var/www", domain, "public", "index.html"))

	link := filepath.Join(root, "etc/nginx/sites-enabled", domain+".conf")
	if err := os.Symlink(filepath.Join("..", "sites-available", domain+".conf"), link); err != nil {
		t.Fatalf("failed to seed the sites-enabled symlink: %v", err)
	}
}

func TestDomainRemoverRemovesEverythingInSandbox(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	seedDomainArtifacts(t, root, "nexus.example.com")

	remover := NewDomainRemover(filesystem.NewPathResolver(root)).(*fsDomainRemover)
	runner := &fakeRunner{}
	remover.runner = runner

	result, err := remover.Remove(ctx, "nexus.example.com", entities.WebServerNginx)
	if err != nil {
		t.Fatalf("unexpected remove error: %v", err)
	}
	if !result.Succeeded() {
		t.Errorf("expected a successful result, got %+v", result.Steps())
	}
	if len(runner.calls) != 0 {
		t.Errorf("expected no host commands in sandbox mode, got %+v", runner.calls)
	}

	for _, rel := range []string{
		"etc/systemd/system/nexus.example.com.service",
		"etc/nginx/sites-available/nexus.example.com.conf",
		"etc/nginx/sites-enabled/nexus.example.com.conf",
		"etc/letsencrypt/live/nexus.example.com",
		"var/www/nexus.example.com",
	} {
		if _, statErr := os.Lstat(filepath.Join(root, rel)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("expected %s to be removed, stat err=%v", rel, statErr)
		}
	}
}

func TestDomainRemoverRunsHostCommands(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	seedDomainArtifacts(t, root, "nexus.example.com")

	runner := &fakeRunner{}
	remover := &fsDomainRemover{
		resolver:    filesystem.NewPathResolver(root),
		runner:      runner,
		runCommands: true,
	}

	result, err := remover.Remove(ctx, "nexus.example.com", entities.WebServerNginx)
	if err != nil {
		t.Fatalf("unexpected remove error: %v", err)
	}
	if !result.Succeeded() {
		t.Errorf("expected a successful result, got %+v", result.Steps())
	}

	assertCalls(t, runner.calls, []recordedCommand{
		{name: "systemctl", args: []string{"stop", "nexus.example.com.service"}},
		{name: "systemctl", args: []string{"disable", "nexus.example.com.service"}},
		{name: "systemctl", args: []string{"daemon-reload"}},
		{name: "nginx", args: []string{"-t"}},
		{name: "systemctl", args: []string{"reload", "nginx"}},
	})
}

func TestDomainRemoverUsesApacheCommands(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	available := filepath.Join(root, "etc/apache2/sites-available/nexus.example.com.conf")
	if err := os.MkdirAll(filepath.Dir(available), 0o755); err != nil {
		t.Fatalf("failed to seed sites-available: %v", err)
	}
	if err := os.WriteFile(available, []byte("x\n"), 0o644); err != nil {
		t.Fatalf("failed to seed the vhost: %v", err)
	}

	runner := &fakeRunner{}
	remover := &fsDomainRemover{
		resolver:    filesystem.NewPathResolver(root),
		runner:      runner,
		runCommands: true,
	}

	if _, err := remover.Remove(ctx, "nexus.example.com", entities.WebServerApache); err != nil {
		t.Fatalf("unexpected remove error: %v", err)
	}

	assertCalls(t, runner.calls, []recordedCommand{
		{name: "apachectl", args: []string{"-t"}},
		{name: "systemctl", args: []string{"reload", "apache2"}},
	})
}

func TestDomainRemoverSkipsMissingArtifacts(t *testing.T) {
	ctx := context.Background()
	runner := &fakeRunner{}
	remover := &fsDomainRemover{
		resolver:    filesystem.NewPathResolver(t.TempDir()),
		runner:      runner,
		runCommands: true,
	}

	result, err := remover.Remove(ctx, "ghost.example.com", entities.WebServerNginx)
	if err != nil {
		t.Fatalf("unexpected remove error: %v", err)
	}
	if !result.Succeeded() {
		t.Errorf("expected skipped steps to count as successful, got %+v", result.Steps())
	}
	if len(runner.calls) != 0 {
		t.Errorf("expected no commands without any artifact, got %+v", runner.calls)
	}
	for _, step := range result.Steps() {
		if step.Status() != entities.StepSkipped {
			t.Errorf("expected a skipped step, got %+v", step)
		}
	}
}

func TestDomainRemoverRejectsUnsafeDomain(t *testing.T) {
	runner := &fakeRunner{}
	remover := &fsDomainRemover{
		resolver:    filesystem.NewPathResolver(t.TempDir()),
		runner:      runner,
		runCommands: true,
	}

	if _, err := remover.Remove(context.Background(), "../etc", entities.WebServerNginx); err == nil {
		t.Fatal("expected an unsafe domain name to be rejected")
	}
	if len(runner.calls) != 0 {
		t.Errorf("expected no commands for an unsafe domain, got %+v", runner.calls)
	}
}

func TestNewDomainRemoverUsesSandboxFlag(t *testing.T) {
	production := NewDomainRemover(filesystem.NewPathResolver("/")).(*fsDomainRemover)
	if !production.runCommands {
		t.Error("expected commands to run against the real host root")
	}

	sandboxed := NewDomainRemover(filesystem.NewPathResolver(t.TempDir())).(*fsDomainRemover)
	if sandboxed.runCommands {
		t.Error("expected commands to be skipped in the development sandbox")
	}
}
