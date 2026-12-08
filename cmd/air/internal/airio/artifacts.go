package airio

const (
	// TrainingConfigName is uploaded into the run's cli_launch directory. The
	// server-side launcher derives requirements.yaml / hyperparameters.yaml from the
	// same directory, so this name is part of the contract.
	TrainingConfigName = "training_config.yaml"

	// MaxConfigYAMLBytes caps training_config.yaml. It is referenced by the Jobs
	// payload and rendered on the run page, so an oversized parameters/command block
	// is rejected before upload; full parameters still ship in hyperparameters.yaml.
	MaxConfigYAMLBytes = 1024 * 1024
)
