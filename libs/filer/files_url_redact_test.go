package filer

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRedactURLQuery(t *testing.T) {
	err := fmt.Errorf("download: %w", &url.Error{Op: "Get", URL: "https://storage.example.com/api/2.0/fs/files/f?X-Databricks-Signature=secret&expires=1", Err: io.ErrUnexpectedEOF})
	err = redactURLQuery(err)
	assert.NotContains(t, err.Error(), "secret")
	assert.Contains(t, err.Error(), "storage.example.com/api/2.0/fs/files/f")
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)

	other := errors.New("no URL")
	assert.Equal(t, other, redactURLQuery(other))
	assert.NoError(t, redactURLQuery(nil))
}
