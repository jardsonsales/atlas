package system

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"atlas/internal/domain/contracts"
	"atlas/internal/domain/entities"
)

const (
	// virtualLetsEncryptDir is the virtual root of the certbot certificate store.
	virtualLetsEncryptDir = "/etc/letsencrypt"
	// vhostFileExtension is the conventional suffix of a per-domain vhost file.
	vhostFileExtension = ".conf"

	nginxBaseDir  = "/etc/nginx"
	apacheBaseDir = "/etc/apache2"
)

type fsDomainRemover struct {
	resolver contracts.PathResolver
	runner   commandRunner
	// runCommands is false in the development sandbox, where no real web server or systemd is
	// available: the files are still removed from the fake root, but commands are skipped.
	runCommands bool
}

// NewDomainRemover creates a DomainRemover that tears a provisioned domain down through the
// PathResolver sandbox and drives the web server and systemctl commands. Commands always run
// without a shell and are skipped in the development sandbox.
func NewDomainRemover(resolver contracts.PathResolver) contracts.DomainRemover {
	return &fsDomainRemover{
		resolver:    resolver,
		runner:      execRunner{},
		runCommands: !resolver.IsSandbox(),
	}
}

// Remove tears the domain down step by step: the backend systemd unit, the vhost (and its
// sites-enabled symlink), the TLS certificate files and finally the domain folder in /var/www.
// Every stage is attempted so a partial failure is still reported step by step.
func (r *fsDomainRemover) Remove(
	ctx context.Context,
	domain string,
	webServerKind entities.WebServerKind,
) (*entities.ProvisioningResult, error) {
	domain = strings.TrimSpace(domain)
	if err := entities.ValidateDomainName(domain); err != nil {
		return nil, err
	}

	steps := make([]entities.ProvisioningStep, 0, 5)
	var failures []error

	systemdSteps, systemdErr := r.removeSystemd(ctx, domain)
	steps = append(steps, systemdSteps...)
	if systemdErr != nil {
		failures = append(failures, systemdErr)
	}

	vhostSteps, vhostErr := r.removeVHost(ctx, domain, webServerKind)
	steps = append(steps, vhostSteps...)
	if vhostErr != nil {
		failures = append(failures, vhostErr)
	}

	certSteps, certErr := r.removeCertificate(domain)
	steps = append(steps, certSteps...)
	if certErr != nil {
		failures = append(failures, certErr)
	}

	folderSteps, folderErr := r.removeDomainRoot(domain)
	steps = append(steps, folderSteps...)
	if folderErr != nil {
		failures = append(failures, folderErr)
	}

	result := entities.NewProvisioningResult(domain, steps)
	if len(failures) > 0 {
		return result, errors.Join(failures...)
	}
	return result, nil
}

// removeSystemd stops, disables and deletes the backend unit of the domain. A domain without an
// installed unit (e.g. a PHP-FPM socket model) has nothing to remove and is reported as skipped.
func (r *fsDomainRemover) removeSystemd(
	ctx context.Context,
	domain string,
) ([]entities.ProvisioningStep, error) {
	unit := entities.UnitNameFor(domain)
	unitPath := r.resolver.Resolve(filepath.Join(virtualSystemdUnitDir, unit))

	if _, err := os.Stat(unitPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []entities.ProvisioningStep{
				skippedStep("Backend service removed", "no backend unit installed for this domain"),
			}, nil
		}
		return []entities.ProvisioningStep{failedStep("Backend service removed", err.Error())}, err
	}

	if r.runCommands {
		if out, err := r.runner.Run(ctx, "systemctl", "stop", unit); err != nil {
			return []entities.ProvisioningStep{failedStep("Backend service removed", commandDetail(out, err))}, err
		}
		if out, err := r.runner.Run(ctx, "systemctl", "disable", unit); err != nil {
			return []entities.ProvisioningStep{failedStep("Backend service removed", commandDetail(out, err))}, err
		}
	}

	if err := os.Remove(unitPath); err != nil {
		return []entities.ProvisioningStep{failedStep("Backend service removed", err.Error())}, err
	}

	if r.runCommands {
		if out, err := r.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
			return []entities.ProvisioningStep{failedStep("Backend service removed", commandDetail(out, err))}, err
		}
	}

	return []entities.ProvisioningStep{
		appliedStep("Backend service removed", unit+" (stop, disable, unit file deleted)"),
	}, nil
}

// removeVHost deletes the sites-enabled symlink and the sites-available vhost file, then
// validates and reloads the web server. Without a detected web server there is nothing to do.
func (r *fsDomainRemover) removeVHost(
	ctx context.Context,
	domain string,
	webServerKind entities.WebServerKind,
) ([]entities.ProvisioningStep, error) {
	base, ok := webServerBaseDir(webServerKind)
	if !ok {
		return []entities.ProvisioningStep{skippedStep("VHost removed", "no web server detected")}, nil
	}

	fileName := domain + vhostFileExtension
	enabled := r.resolver.Resolve(path.Join(base, "sites-enabled", fileName))
	available := r.resolver.Resolve(path.Join(base, "sites-available", fileName))

	removed := false
	for _, target := range []string{enabled, available} {
		existed, err := removeFileIfExists(target)
		if err != nil {
			return []entities.ProvisioningStep{failedStep("VHost removed", err.Error())}, err
		}
		if existed {
			removed = true
		}
	}

	if !removed {
		return []entities.ProvisioningStep{skippedStep("VHost removed", "no vhost file found for this domain")}, nil
	}

	steps := []entities.ProvisioningStep{appliedStep("VHost removed", available)}

	if !r.runCommands {
		steps = append(steps, skippedStep("Web server reload", "sandbox mode: command not executed"))
		return steps, nil
	}

	reloadStep, err := reloadWebServer(ctx, r.runner, webServerKind)
	steps = append(steps, reloadStep)
	return steps, err
}

// removeCertificate deletes the certbot certificate files of the domain (live, archive and the
// renewal configuration) so no renewal keeps running for a removed domain.
func (r *fsDomainRemover) removeCertificate(domain string) ([]entities.ProvisioningStep, error) {
	removed := make([]string, 0, 3)

	for _, dir := range []string{
		path.Join(virtualLetsEncryptDir, "live", domain),
		path.Join(virtualLetsEncryptDir, "archive", domain),
	} {
		real := r.resolver.Resolve(dir)
		existed, err := removeDirIfExists(real)
		if err != nil {
			return []entities.ProvisioningStep{failedStep("TLS certificate removed", err.Error())}, err
		}
		if existed {
			removed = append(removed, real)
		}
	}

	renewal := r.resolver.Resolve(path.Join(virtualLetsEncryptDir, "renewal", domain+".conf"))
	if existed, err := removeFileIfExists(renewal); err != nil {
		return []entities.ProvisioningStep{failedStep("TLS certificate removed", err.Error())}, err
	} else if existed {
		removed = append(removed, renewal)
	}

	if len(removed) == 0 {
		return []entities.ProvisioningStep{
			skippedStep("TLS certificate removed", "no certificate found for this domain"),
		}, nil
	}

	return []entities.ProvisioningStep{
		appliedStep("TLS certificate removed", strings.Join(removed, ", ")),
	}, nil
}

// removeDomainRoot deletes the domain folder in /var/www recursively.
func (r *fsDomainRemover) removeDomainRoot(domain string) ([]entities.ProvisioningStep, error) {
	root := r.resolver.Resolve(path.Join("/var/www", domain))

	existed, err := removeDirIfExists(root)
	if err != nil {
		return []entities.ProvisioningStep{failedStep("Domain folder removed", err.Error())}, err
	}
	if !existed {
		return []entities.ProvisioningStep{
			skippedStep("Domain folder removed", "no folder found for this domain"),
		}, nil
	}

	return []entities.ProvisioningStep{appliedStep("Domain folder removed", root)}, nil
}

// webServerBaseDir returns the /etc/<server> base directory of the detected web server.
func webServerBaseDir(kind entities.WebServerKind) (string, bool) {
	switch kind {
	case entities.WebServerNginx:
		return nginxBaseDir, true
	case entities.WebServerApache:
		return apacheBaseDir, true
	default:
		return "", false
	}
}

// removeFileIfExists removes a file (or symlink) and reports whether it existed.
func removeFileIfExists(path string) (bool, error) {
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	return true, nil
}

// removeDirIfExists removes a directory tree and reports whether it existed.
func removeDirIfExists(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := os.RemoveAll(path); err != nil {
		return false, err
	}
	return true, nil
}
