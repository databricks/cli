package private_access

func init() {
	// sdk-go would let account_id in --json redirect a replacement to another account.
	settings := climodMapping.Schemas["networking/v1.PrivateAccessSettings"]
	delete(settings.Fields, "account_id")
}
