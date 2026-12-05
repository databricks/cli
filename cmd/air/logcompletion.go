package aircmd

import (
	"context"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

const (
	logCompletionContextLines = 16
	logCompletionRule         = "================================"
)

const (
	completionOpeningRule = iota
	completionHeader
	completionHeaderRule
	completionTiming
	completionAfterSetup
	completionAfterUserCode
	completionResult
	completionLegacyUserCode
	completionClosingRule
)

var logCompletionSettleTime = 5 * time.Second

// logCompletion recognizes the entry script's complete success summary.
// It describes the selected node's command, not the Jobs run.
type logCompletion struct {
	step     int
	complete bool
}

func (c *logCompletion) observe(body string) {
	for line := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
		c.observeLine(line)
	}
}

func (c *logCompletion) observeLine(line string) {
	c.complete = false
	next := completionOpeningRule
	if line == logCompletionRule {
		next = completionHeader
	}
	switch c.step {
	case completionHeader:
		if line == "Execution Summary" {
			next = completionHeaderRule
		}
	case completionHeaderRule:
		if line == logCompletionRule {
			next = completionTiming
		}
	case completionTiming:
		switch {
		case hasSummaryValue(line, "Environment setup: "):
			next = completionAfterSetup
		case hasSummaryValue(line, "User code: "):
			next = completionAfterUserCode
		case hasSummaryValue(line, "Time in container: "):
			next = completionResult
		case hasSummaryValue(line, "Total time: "):
			next = completionLegacyUserCode
		}
	case completionAfterSetup:
		switch {
		case hasSummaryValue(line, "User code: "):
			next = completionAfterUserCode
		case hasSummaryValue(line, "Time in container: "):
			next = completionResult
		}
	case completionAfterUserCode:
		if hasSummaryValue(line, "Time in container: ") {
			next = completionResult
		}
	case completionLegacyUserCode:
		if hasSummaryValue(line, "User code execution time: ") {
			next = completionResult
			break
		}
		fallthrough
	case completionResult:
		if hasSummaryValue(line, "Completed at ") {
			next = completionClosingRule
		}
	case completionClosingRule:
		if line == logCompletionRule {
			c.complete = true
		}
	}
	c.step = next
}

func hasSummaryValue(line, prefix string) bool {
	value, ok := strings.CutPrefix(line, prefix)
	return ok && strings.TrimSpace(value) != ""
}

func (c *logCompletion) succeeded() bool {
	return c.complete
}

// runLogCompletion waits for every node's successful summary to remain unchanged.
type runLogCompletion struct {
	nodes      int
	attempt    int
	tails      [][]string
	seenAt     time.Time
	quietPolls int
}

func (c *runLogCompletion) reset() {
	*c = runLogCompletion{nodes: c.nodes}
}

func (c *runLogCompletion) check(ctx context.Context, attempt int, readTail func(context.Context, int, int) ([]string, error)) bool {
	if c.nodes <= 0 {
		c.reset()
		return false
	}

	tails := make([][]string, c.nodes)
	group, probeCtx := errgroup.WithContext(ctx)
	group.SetLimit(downloadConcurrency)
	for node := range c.nodes {
		group.Go(func() error {
			lines, err := readTail(probeCtx, node, attempt)
			if err != nil {
				return err
			}
			tails[node] = slices.Clone(lines)
			return nil
		})
	}
	if err := group.Wait(); err != nil || ctx.Err() != nil {
		c.reset()
		return false
	}
	for _, lines := range tails {
		var summary logCompletion
		for _, line := range lines {
			summary.observe(line)
		}
		if !summary.succeeded() {
			c.reset()
			return false
		}
	}

	now := time.Now()
	if attempt != c.attempt || !slices.EqualFunc(tails, c.tails, slices.Equal[[]string]) {
		c.attempt = attempt
		c.tails = tails
		c.seenAt = now
		c.quietPolls = 0
		return false
	}
	c.quietPolls++
	return c.quietPolls >= bricklensTerminalEmptyPolls && now.Sub(c.seenAt) >= logCompletionSettleTime
}
