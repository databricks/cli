// Package landing renders the standalone HTML callback page shown in the
// browser after an OAuth login redirect.
package landing

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/url"
	"strings"
	"unicode"
)

//go:embed page.tmpl
var pageTmpl string

// IconTone controls the background and icon tint of a card's icon tile.
type IconTone string

const (
	IconToneAccent IconTone = "accent"
	IconToneAI     IconTone = "ai"
)

// Icon identifies a compile-time embedded SVG icon rendered beside a card's
// heading. FS must contain trusted SVG assets (such as an embed.FS).
type Icon struct {
	FS   fs.FS
	Path string
	Tone IconTone
}

// Card defines an optional desktop-only callout band rendered below the
// authentication status on the OAuth callback landing page. It is omitted on
// error pages and hidden on narrow/mobile viewports.
type Card struct {
	// Title is the section heading. Cards with an empty Title are omitted.
	Title string
	// Description is a concise summary rendered under the heading.
	Description string
	// Icon is an optional embedded SVG rendered in a 32x32 tile beside Title.
	Icon Icon
	// Command holds an optional copy-paste terminal command.
	Command Command
	// Note is an optional follow-up line rendered below the command block.
	// Backtick-delimited spans (e.g. `genie`) render as inline code.
	Note string
	// Links holds optional external links rendered at the bottom of the section.
	// Only http and https URLs without userinfo are rendered.
	Links []Link
}

// Command describes a copyable terminal command in a Card.
type Command struct {
	// Prompt is the non-selectable shell prompt prefix, e.g. "$" or "PS>".
	// Defaults to "$" when empty.
	Prompt string
	// Text is trimmed and then displayed and copied to the clipboard.
	Text string
}

// Link is a labeled link rendered in a Card.
type Link struct {
	Label string
	URL   string
}

// Data holds the inputs for rendering the OAuth callback landing page.
type Data struct {
	CSPNonce         string
	Error            string
	ErrorDescription string
	Profile          string
	WorkspaceHost    string
	WorkspaceID      string
	AccountID        string
	AccountHost      string
	Card             *Card
}

type templateData struct {
	CSPNonce         string
	Error            string
	ErrorTitle       string
	ErrorDescription string
	Fields           []preparedField
	Card             *preparedCard
}

type preparedField struct {
	Label    string
	Value    string
	URL      string
	Emphasis bool
	Tabular  bool
}

type preparedCard struct {
	Title       string
	Description string
	IconSVG     template.HTML
	IconTone    IconTone
	Command     *preparedCommand
	Note        []codeSpan
	Links       []Link
}

type preparedCommand struct {
	Prompt string
	Text   string
}

// codeSpan is a plain-text or inline-code segment produced by parseInlineCode
// so html/template auto-escapes all text without template.HTML.
type codeSpan struct {
	Text string
	Code bool
}

// ParseTemplate parses the embedded landing page HTML template.
func ParseTemplate() (*template.Template, error) {
	return template.New("page").Parse(pageTmpl)
}

// GenerateCSPNonce returns a random URL-safe base64 nonce for the inline
// <style> and <script> tags.
func GenerateCSPNonce() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generating CSP nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// CSPHeader returns the Content-Security-Policy header value matching the
// embedded template's inline <style>, <script>, and data-URI favicon.
func CSPHeader(nonce string) string {
	return fmt.Sprintf(
		"default-src 'none'; img-src data:; style-src 'nonce-%s'; script-src 'nonce-%s'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
		nonce,
		nonce,
	)
}

// Render executes tmpl with prepared template data derived from d.
func Render(w io.Writer, tmpl *template.Template, d Data) error {
	return tmpl.Execute(w, prepareData(d))
}

func prepareData(d Data) templateData {
	td := templateData{
		CSPNonce:         d.CSPNonce,
		Error:            d.Error,
		ErrorTitle:       formatErrorTitle(d.Error),
		ErrorDescription: strings.TrimSpace(d.ErrorDescription),
		Fields:           prepareFields(d),
	}
	if d.Error == "" && d.Card != nil {
		td.Card = prepareCard(d.Card)
	}
	return td
}

func prepareFields(d Data) []preparedField {
	var fields []preparedField
	if p := strings.TrimSpace(d.Profile); p != "" {
		fields = append(fields, preparedField{
			Label:    "Profile",
			Value:    p,
			Emphasis: true,
		})
	}

	wsID := strings.TrimSpace(d.WorkspaceID)
	switch {
	case d.WorkspaceHost != "":
		if target := formatTargetURL(d.WorkspaceHost, wsID); target != "" {
			fields = append(fields, preparedField{
				Label: "Workspace",
				Value: target,
				URL:   target,
			})
		}
	case d.AccountHost != "" && wsID != "":
		if target := formatTargetURL(d.AccountHost, wsID); target != "" {
			fields = append(fields, preparedField{
				Label: "Workspace",
				Value: target,
				URL:   target,
			})
		}
	case d.AccountHost != "":
		if target := formatTargetURL(d.AccountHost, ""); target != "" {
			fields = append(fields, preparedField{
				Label: "Account",
				Value: target,
				URL:   target,
			})
		}
	}

	if acct := strings.TrimSpace(d.AccountID); acct != "" {
		fields = append(fields, preparedField{
			Label:   "Account ID",
			Value:   acct,
			Tabular: true,
		})
	}
	return fields
}

func readEmbeddedSVG(fsys fs.FS, name string) template.HTML {
	if fsys == nil || strings.TrimSpace(name) == "" {
		return ""
	}
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return ""
	}
	return template.HTML(strings.TrimSpace(string(raw))) // #nosec G203
}

func parseSafeHTTPURL(raw string) (*url.URL, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return nil, false
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, false
	}
	return u, true
}

// formatTargetURL normalizes a workspace or account host URL (keeping its
// https:// or http:// scheme) and, when workspaceID is provided and not
// already encoded in the hostname or query, appends `/?w=<workspaceID>` for
// SPOG workspace navigation.
func formatTargetURL(rawHost, workspaceID string) string {
	u, ok := parseSafeHTTPURL(rawHost)
	if !ok {
		return ""
	}
	u.Fragment = ""
	if workspaceID != "" && !hasWorkspaceIDInURL(u, workspaceID) {
		if u.Path == "" {
			u.Path = "/"
		}
		q := u.Query()
		q.Set("w", workspaceID)
		u.RawQuery = q.Encode()
	} else if u.Path == "/" && u.RawQuery == "" {
		u.Path = ""
	}
	return u.String()
}

func hasWorkspaceIDInURL(u *url.URL, workspaceID string) bool {
	if remainder, ok := strings.CutPrefix(strings.ToLower(u.Hostname()), "adb-"+strings.ToLower(workspaceID)); ok {
		if remainder == "" || strings.HasPrefix(remainder, ".") {
			return true
		}
	}
	q := u.Query()
	return q.Get("w") != "" || q.Get("o") != ""
}

// formatErrorTitle converts an OAuth error code such as "access_denied" into
// sentence case ("Access denied").
func formatErrorTitle(code string) string {
	if code == "" {
		return ""
	}
	cleaned := strings.Join(strings.Fields(strings.ReplaceAll(code, "_", " ")), " ")
	if cleaned == "" {
		return "Authentication failed"
	}
	runes := []rune(strings.ToLower(cleaned))
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func prepareCard(card *Card) *preparedCard {
	title := strings.TrimSpace(card.Title)
	if title == "" {
		return nil
	}

	var cmd *preparedCommand
	if cmdText := strings.TrimSpace(card.Command.Text); cmdText != "" {
		prompt := strings.TrimSpace(card.Command.Prompt)
		if prompt == "" {
			prompt = "$"
		}
		cmd = &preparedCommand{
			Prompt: prompt,
			Text:   cmdText,
		}
	}

	links := make([]Link, 0, len(card.Links))
	for _, l := range card.Links {
		label := strings.TrimSpace(l.Label)
		u, ok := parseSafeHTTPURL(l.URL)
		if label == "" || !ok {
			continue
		}
		links = append(links, Link{Label: label, URL: u.String()})
	}

	return &preparedCard{
		Title:       title,
		Description: strings.TrimSpace(card.Description),
		IconSVG:     readEmbeddedSVG(card.Icon.FS, card.Icon.Path),
		IconTone:    card.Icon.Tone,
		Command:     cmd,
		Note:        parseInlineCode(strings.TrimSpace(card.Note)),
		Links:       links,
	}
}

// parseInlineCode splits text into plain runs and backtick-delimited inline
// code spans. Unmatched backticks and empty backtick pairs remain plain text,
// and scanning continues after an empty pair so later code spans still parse.
func parseInlineCode(input string) []codeSpan {
	if input == "" {
		return nil
	}
	var spans []codeSpan
	var plain strings.Builder

	for len(input) > 0 {
		openIdx := strings.IndexByte(input, '`')
		if openIdx == -1 {
			plain.WriteString(input)
			break
		}
		closeRel := strings.IndexByte(input[openIdx+1:], '`')
		if closeRel == -1 {
			plain.WriteString(input)
			break
		}
		if closeRel == 0 {
			plain.WriteString(input[:openIdx+2])
			input = input[openIdx+2:]
			continue
		}
		plain.WriteString(input[:openIdx])
		if plain.Len() > 0 {
			spans = append(spans, codeSpan{Text: plain.String()})
			plain.Reset()
		}
		spans = append(spans, codeSpan{Text: input[openIdx+1 : openIdx+1+closeRel], Code: true})
		input = input[openIdx+1+closeRel+1:]
	}
	if plain.Len() > 0 {
		spans = append(spans, codeSpan{Text: plain.String()})
	}
	return spans
}
