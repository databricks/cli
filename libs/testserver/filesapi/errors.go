package filesapi

import "net/http"

func filesAPIError(status int, code, message string) Response {
	return Response{
		StatusCode: status,
		Body:       map[string]string{"error_code": code, "message": message},
	}
}

// filesAPIErrorInfo is a Files API error with the ErrorInfo detail a
// workspace adds to it.
func filesAPIErrorInfo(status int, code, message, reason string) Response {
	return Response{
		StatusCode: status,
		Body: map[string]any{
			"error_code": code,
			"message":    message,
			"details": []map[string]string{{
				"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
				"domain": "filesystem.databricks.com",
				"reason": reason,
			}},
		},
	}
}

// fileAlreadyExists is what the Files API returns for an upload onto an existing
// file without overwrite, on PUT /api/2.0/fs/files, PUT /api/3.0/fs/files and a
// multipart complete-upload alike (checked against a workspace).
func fileAlreadyExists(string) Response {
	return Response{
		StatusCode: http.StatusConflict,
		Body: map[string]any{
			"error_code": "ALREADY_EXISTS",
			"message":    "The file being created already exists.",
			"details": []map[string]string{{
				"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
				"domain": "filesystem.databricks.com",
				"reason": "FILES_API_FILE_ALREADY_EXISTS",
			}},
		},
	}
}
