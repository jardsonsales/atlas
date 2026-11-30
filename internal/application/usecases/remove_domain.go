package usecases

import (
	"context"
	"errors"
	"strings"

	"atlas/internal/domain/contracts"
	"atlas/internal/domain/entities"
)

type removeDomainUseCase struct {
	remover contracts.DomainRemover
	repo    contracts.DomainConfigRepository
}

// NewRemoveDomainUseCase creates a contract-oriented implementation of RemoveDomainUseCase. It
// validates the domain name, tears the domain down on the host (systemd unit, vhost, TLS
// certificate and /var/www folder) and finally drops its saved configuration from the store.
// The operation port the domain had used stays reserved, so it is never handed out again.
func NewRemoveDomainUseCase(
	remover contracts.DomainRemover,
	repo contracts.DomainConfigRepository,
) contracts.RemoveDomainUseCase {
	return &removeDomainUseCase{
		remover: remover,
		repo:    repo,
	}
}

func (uc *removeDomainUseCase) Execute(
	ctx context.Context,
	domainName string,
	webServerKind entities.WebServerKind,
) (*entities.ProvisioningResult, error) {
	name := strings.TrimSpace(domainName)
	if err := entities.ValidateDomainName(name); err != nil {
		return nil, err
	}

	result, removeErr := uc.remover.Remove(ctx, name, webServerKind)

	steps := make([]entities.ProvisioningStep, 0)
	if result != nil {
		steps = append(steps, result.Steps()...)
	}

	// The saved plan is dropped last so a failed teardown leaves it available for a retry.
	configStep, configErr := uc.removeSavedConfig(ctx, name)
	steps = append(steps, configStep)

	combined := entities.NewProvisioningResult(name, steps)
	if removeErr != nil {
		return combined, removeErr
	}
	if configErr != nil {
		return combined, configErr
	}
	return combined, nil
}

// removeSavedConfig drops the domain configuration from the store, reporting whether one existed.
func (uc *removeDomainUseCase) removeSavedConfig(
	ctx context.Context,
	domain string,
) (entities.ProvisioningStep, error) {
	if _, err := uc.repo.FindByDomain(ctx, domain); err != nil {
		if errors.Is(err, contracts.ErrDomainConfigNotFound) {
			return entities.NewProvisioningStep(
				"Saved configuration removed",
				entities.StepSkipped,
				"no saved configuration for this domain",
			), nil
		}
		return entities.NewProvisioningStep(
			"Saved configuration removed",
			entities.StepFailed,
			err.Error(),
		), err
	}

	if err := uc.repo.Delete(ctx, domain); err != nil {
		return entities.NewProvisioningStep(
			"Saved configuration removed",
			entities.StepFailed,
			err.Error(),
		), err
	}

	return entities.NewProvisioningStep(
		"Saved configuration removed",
		entities.StepApplied,
		"entry deleted from the config store",
	), nil
}
