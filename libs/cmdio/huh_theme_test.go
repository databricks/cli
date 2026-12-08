package cmdio

import (
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/assert"
)

// The default theme keeps huh v1's option text and blurred button colors on
// both backgrounds, where huh v2.0.3's ThemeCharm has them swapped.
func TestHuhThemeKeepsReadableOptions(t *testing.T) {
	tests := []struct {
		name     string
		isDark   bool
		optionFg color.Color
		buttonBg color.Color
	}{
		{
			name:     "light",
			isDark:   false,
			optionFg: lipgloss.Color("235"),
			buttonBg: lipgloss.Color("252"),
		},
		{
			name:     "dark",
			isDark:   true,
			optionFg: lipgloss.Color("252"),
			buttonBg: lipgloss.Color("237"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := huhTheme().Theme(tt.isDark)
			assert.Equal(t, tt.optionFg, s.Focused.UnselectedOption.GetForeground())
			assert.Equal(t, tt.optionFg, s.Focused.Option.GetForeground())
			assert.Equal(t, tt.buttonBg, s.Focused.BlurredButton.GetBackground())
		})
	}
}
