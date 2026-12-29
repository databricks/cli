package cmdiotest

import (
	"testing"

	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/pipeterm"
	"github.com/databricks/cli/libs/termemu/termtest"
	"github.com/stretchr/testify/require"
)

// While the leftover is read, the program has returned and its input is closed,
// but pipeterm does not report it done until the read ends. A key typed then is
// dropped, as one typed after the exit is, instead of failing the test.
func TestTypeDuringLeftoverCaptureIsDropped(t *testing.T) {
	pt, err := pipeterm.New(20, 3)
	require.NoError(t, err)
	capturing := make(chan struct{})
	defer close(capturing)
	pt.Run(func() error {
		<-capturing
		return nil
	})
	p := &Program[struct{}]{t: t, pt: pt, returned: make(chan struct{})}
	p.Session = termtest.New(t, pt, pt.Raw, func() { _ = pt.Close() }, driver.Options{})
	close(p.returned)
	require.NoError(t, pt.CloseInput())

	p.Type("late")
}
