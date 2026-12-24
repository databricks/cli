package landing

import (
	"bytes"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func renderForTest(t *testing.T, d Data) string {
	t.Helper()
	tmpl, err := ParseTemplate()
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, Render(&buf, tmpl, d))
	return buf.String()
}

func TestFormatTargetURL(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		workspaceID string
		want        string
	}{
		{
			name: "https preserves scheme and strips bare trailing slash",
			raw:  "https://adb-123.azuredatabricks.test/",
			want: "https://adb-123.azuredatabricks.test",
		},
		{
			name: "http preserves scheme",
			raw:  "http://127.0.0.1:8080",
			want: "http://127.0.0.1:8080",
		},
		{
			name:        "spog host appends workspace query parameter",
			raw:         "https://spog.databricks.test",
			workspaceID: "1234567890",
			want:        "https://spog.databricks.test/?w=1234567890",
		},
		{
			name:        "adb hostname skips duplicate workspace query parameter",
			raw:         "https://adb-123456.7.azuredatabricks.test",
			workspaceID: "123456",
			want:        "https://adb-123456.7.azuredatabricks.test",
		},
		{
			name:        "existing o query param is preserved without duplicating w",
			raw:         "https://ws.databricks.test/?o=123",
			workspaceID: "123",
			want:        "https://ws.databricks.test/?o=123",
		},
		{
			name: "rejects javascript scheme",
			raw:  "javascript:alert(1)",
			want: "",
		},
		{
			name: "rejects userinfo",
			raw:  "https://user:pass@ws.databricks.test",
			want: "",
		},
		{
			name: "rejects empty hostname",
			raw:  "https://:443",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, formatTargetURL(tc.raw, tc.workspaceID))
		})
	}
}

func TestFormatErrorTitle(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "snake_case",
			in:   "access_denied",
			want: "Access denied",
		},
		{
			name: "uppercase",
			in:   "INVALID_REQUEST",
			want: "Invalid request",
		},
		{
			name: "underscores only falls back",
			in:   "___",
			want: "Authentication failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, formatErrorTitle(tc.in))
		})
	}
}

func TestParseInlineCode(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []codeSpan
	}{
		{
			name: "single inline code span",
			in:   "Run `genie` in your project folder.",
			want: []codeSpan{
				{Text: "Run "},
				{Text: "genie", Code: true},
				{Text: " in your project folder."},
			},
		},
		{
			name: "multiple inline code spans",
			in:   "Edit `databricks.yml`, then run `databricks bundle deploy`.",
			want: []codeSpan{
				{Text: "Edit "},
				{Text: "databricks.yml", Code: true},
				{Text: ", then run "},
				{Text: "databricks bundle deploy", Code: true},
				{Text: "."},
			},
		},
		{
			name: "unmatched backtick stays plain text",
			in:   "Keep `open backtick",
			want: []codeSpan{
				{Text: "Keep `open backtick"},
			},
		},
		{
			name: "empty backticks stay plain text without hiding later spans",
			in:   "Empty `` then `genie` works.",
			want: []codeSpan{
				{Text: "Empty `` then "},
				{Text: "genie", Code: true},
				{Text: " works."},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, parseInlineCode(tc.in))
		})
	}
}

func TestRender_States(t *testing.T) {
	iconFS := fstest.MapFS{
		"icons/test.svg": {Data: []byte(`<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="6"/></svg>`)},
	}
	sampleCard := &Card{
		Title:       "Try Genie <script>alert(1)</script>",
		Description: "Inspect data and <b>run</b> jobs.",
		Icon: Icon{
			FS:   iconFS,
			Path: "icons/test.svg",
			Tone: IconToneAI,
		},
		Command: Command{
			Prompt: "PS>",
			Text:   `irm https://databricks.test/install.ps1 | iex <tag>`,
		},
		Note: "Run `genie` in your <img> folder.",
		Links: []Link{
			{
				Label: "Genie Code CLI documentation",
				URL:   "https://docs.databricks.test/genie",
			},
			{
				Label: "Unsafe link",
				URL:   "javascript:alert(1)",
			},
			{
				Label: "Userinfo link",
				URL:   "https://user@docs.databricks.test/genie",
			},
		},
	}

	t.Run("legacy workspace success renders clickable https Workspace link without ?w= and escapes HTML", func(t *testing.T) {
		html := renderForTest(t, Data{
			CSPNonce:      "test-nonce",
			Profile:       "dev",
			WorkspaceHost: "https://ws.databricks.test",
			WorkspaceID:   "6051921418418893",
			Card:          sampleCard,
		})
		assert.Contains(t, html, "Authenticated")
		assert.Contains(t, html, "Return to your terminal to finish login. You can close this tab.")
		assert.Contains(t, html, `<dt class="identity-label">Profile</dt>`)
		assert.Contains(t, html, `<dd class="identity-value identity-value--emphasis">dev</dd>`)
		assert.Contains(t, html, `<dt class="identity-label">Workspace</dt>`)
		assert.Contains(t, html, `<a class="identity-link" href="https://ws.databricks.test" rel="noopener noreferrer">https://ws.databricks.test</a>`)
		assert.Contains(t, html, `role="img" aria-label="Databricks"`)
		assert.Contains(t, html, "tip-icon-tile--ai")
		assert.Contains(t, html, `<circle cx="8" cy="8" r="6"/>`)
		assert.Contains(t, html, "&lt;script&gt;alert(1)&lt;/script&gt;")
		assert.Contains(t, html, "&lt;b&gt;run&lt;/b&gt;")
		assert.Contains(t, html, "&lt;img&gt;")
		assert.Contains(t, html, `&lt;tag&gt;`)
		assert.Contains(t, html, "Genie Code CLI documentation")
		assert.Contains(t, html, "Databricks CLI documentation")

		assert.NotContains(t, html, "Unsafe link")
		assert.NotContains(t, html, "Userinfo link")
		assert.NotContains(t, html, "javascript:")
		assert.NotContains(t, html, `<script>alert(1)`)
	})

	t.Run("spog workspace success renders clickable Workspace URL with ?w= and Account ID", func(t *testing.T) {
		html := renderForTest(t, Data{
			CSPNonce:    "test-nonce",
			Profile:     "spog",
			AccountHost: "https://spog.cloud.databricks.test",
			WorkspaceID: "1234567890",
			AccountID:   "12345678-1234-1234-1234-1234567890ab",
		})
		assert.Contains(t, html, `<dt class="identity-label">Workspace</dt>`)
		assert.Contains(t, html, `<a class="identity-link" href="https://spog.cloud.databricks.test/?w=1234567890" rel="noopener noreferrer">https://spog.cloud.databricks.test/?w=1234567890</a>`)
		assert.Contains(t, html, `<dt class="identity-label">Account ID</dt>`)
		assert.Contains(t, html, `<dd class="identity-value identity-value--tabular">12345678-1234-1234-1234-1234567890ab</dd>`)
		assert.NotContains(t, html, "<script")
	})

	t.Run("account success renders clickable Account URL and Account ID", func(t *testing.T) {
		html := renderForTest(t, Data{
			CSPNonce:    "test-nonce",
			Profile:     "acct",
			AccountID:   "12345678-1234-1234-1234-1234567890ab",
			AccountHost: "https://accounts.cloud.databricks.test",
		})
		assert.Contains(t, html, `<dt class="identity-label">Profile</dt>`)
		assert.Contains(t, html, `<dt class="identity-label">Account</dt>`)
		assert.Contains(t, html, `<a class="identity-link" href="https://accounts.cloud.databricks.test" rel="noopener noreferrer">https://accounts.cloud.databricks.test</a>`)
		assert.Contains(t, html, `<dt class="identity-label">Account ID</dt>`)
		assert.Contains(t, html, `<dd class="identity-value identity-value--tabular">12345678-1234-1234-1234-1234567890ab</dd>`)
		assert.NotContains(t, html, "<script")
	})

	t.Run("error omits card and identity list and escapes error description", func(t *testing.T) {
		html := renderForTest(t, Data{
			CSPNonce:         "test-nonce",
			Error:            "access_denied",
			ErrorDescription: "User declined <script>alert(1)</script> authorization.",
			WorkspaceHost:    "https://ws.databricks.test",
			Profile:          "dev",
			Card:             sampleCard,
		})
		assert.Contains(t, html, "Access denied")
		assert.Contains(t, html, "User declined &lt;script&gt;alert(1)&lt;/script&gt; authorization.")
		assert.Contains(t, html, "Close this tab, check your terminal for details, and try again.")
		assert.NotContains(t, html, `<aside class="tip-band"`)
		assert.NotContains(t, html, `<dl class="identity-list">`)
	})

	t.Run("whitespace-only error description falls back to default message", func(t *testing.T) {
		html := renderForTest(t, Data{
			CSPNonce:         "test-nonce",
			Error:            "access_denied",
			ErrorDescription: "   \t  ",
		})
		assert.Contains(t, html, "The authentication request did not complete.")
	})
}
