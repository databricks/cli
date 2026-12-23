package budgets

func init() {
	// sdk-go uses budget.account_id from --json in the URL. Only the configured
	// account should determine where the CLI creates or updates a budget.
	schemas := climodMapping.Schemas
	delete(schemas["budgets/v1.CreateBudgetConfigurationBudget"].Fields, "account_id")
	delete(schemas["budgets/v1.UpdateBudgetConfigurationBudget"].Fields, "account_id")
}
