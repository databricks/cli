package testserver

// Apps and Environments expose the same long-running operation format.
type longRunningOperation struct {
	Name     string            `json:"name"`
	Done     bool              `json:"done"`
	Metadata map[string]string `json:"metadata,omitempty"`
	Response any               `json:"response,omitempty"`
}

// Creates finish by the first poll. Other operations report progress once so
// --no-wait can observe an operation that is still running.
func startOperation(
	operations map[string]longRunningOperation, name string, result any, metadataType string,
) Response {
	op := longRunningOperation{Name: name}
	if metadataType != "" {
		op.Metadata = map[string]string{"@type": "type.googleapis.com/" + metadataType}
	}
	operations[name] = longRunningOperation{
		Name:     name,
		Done:     metadataType == "",
		Metadata: op.Metadata,
		Response: result,
	}
	return Response{Body: op}
}

func pollOperation(operations map[string]longRunningOperation, name string) Response {
	op, ok := operations[name]
	if !ok {
		return apiError(404, "RESOURCE_DOES_NOT_EXIST", "No such operation: "+name)
	}
	if !op.Done {
		operations[name] = longRunningOperation{
			Name:     name,
			Done:     true,
			Response: op.Response,
		}
		op.Response = nil
	}
	return Response{Body: op}
}
