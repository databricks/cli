package configdiff

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Heading starts the report, which is how the workflow finds its earlier comment.
const Heading = "## Acceptance test config changes"

const (
	// Up to this many changed tests, the report shows each test's diff; above it, it shows
	// each distinct change once, with the tests that have it.
	maxPerTestChanges = 10

	// The most lines a list of test names takes before tests are counted per directory.
	maxNameLines = 15

	// GitHub rejects comments over 65536 characters; this leaves room for the links the
	// workflow adds.
	maxReportSize = 60000
)

// Report returns a markdown report of how the configs changed from base to head, or "" if none
// did.
func Report(base, head Configs) string {
	changes := changes(base, head)
	if len(changes) == 0 {
		return ""
	}

	added, removed := 0, 0
	for _, c := range changes {
		if c.added {
			added++
		} else if c.removed {
			removed++
		}
	}

	var out strings.Builder
	out.WriteString(Heading + "\n\n")
	fmt.Fprintf(&out, "%s changed the settings that decide where and how they run (`out.test.toml`): %d modified, %d added, %d removed.\n\n",
		plural(len(changes), "test"), len(changes)-added-removed, added, removed)

	var blocks []string
	if len(changes) <= maxPerTestChanges {
		for _, c := range changes {
			blocks = append(blocks, perTestBlock(c))
		}
	} else {
		all := slices.Collect(maps.Keys(head))
		for dir := range base {
			if _, ok := head[dir]; !ok {
				all = append(all, dir)
			}
		}
		for _, g := range groups(changes) {
			blocks = append(blocks, groupBlock(g, all))
		}
	}

	for i, block := range blocks {
		if out.Len()+len(block) > maxReportSize {
			fmt.Fprintf(&out, "_%s omitted to fit the comment._\n", plural(len(blocks)-i, "more change"))
			break
		}
		out.WriteString(block)
	}
	return out.String()
}

func perTestBlock(c change) string {
	status := "modified"
	if c.added {
		status = "added"
	} else if c.removed {
		status = "removed"
	}
	return details(fmt.Sprintf("<code>TestAccept/%s</code> (%s)", htmlEscape(c.dir), status), fence("diff", diff(c.before, c.after)))
}

func groupBlock(g *group, all []string) string {
	var summary, body string
	tests := plural(len(g.dirs), "test")
	switch g.kind {
	case kindAddedTest:
		summary = "<b>" + tests + "</b> added"
		body = fence("diff", prefixLines("+", g.config))
	case kindRemovedTest:
		summary = "<b>" + tests + "</b> removed"
		body = fence("diff", prefixLines("-", g.config))
	default:
		summary = "<b>" + tests + "</b>: " + describe(g)
		body = fence("diff", diff(g.before, g.after))
	}
	names := fence("", strings.Join(Names(g.dirs, all, maxNameLines), "\n")+"\n")
	return details(summary, names+body)
}

// describe says in one line how a setting changed, quoting the values if they are short.
func describe(g *group) string {
	switch {
	case g.before == "" && isShort(g.after):
		return "added " + code(g.after)
	case g.after == "" && isShort(g.before):
		return "removed " + code(g.before)
	case g.before == "":
		return "added " + code(g.key)
	case g.after == "":
		return "removed " + code(g.key)
	case isShort(g.before) && isShort(g.after):
		return code(g.before) + " → " + code(g.after)
	default:
		return "changed " + code(g.key)
	}
}

// isShort reports whether a setting fits in the one line that describes its change.
func isShort(text string) bool {
	const maxInline = 60
	line := strings.TrimSuffix(text, "\n")
	return line != "" && !strings.Contains(line, "\n") && len(line) <= maxInline
}

func code(text string) string {
	return "<code>" + htmlEscape(strings.TrimSuffix(text, "\n")) + "</code>"
}

// Names lists the go test names of dirs in at most maxLines lines. When the dirs do not fit,
// the ones under a common directory are counted instead of listed, against all the test dirs
// there: "TestAccept/bundle/{all 12 tests}" or "TestAccept/bundle/{12 of 300 tests}".
//
// It starts from a single line that counts every dir and splits the largest count into its
// subdirectories for as long as the lines fit.
func Names(dirs, all []string, maxLines int) []string {
	nodes := []node{{dirs: slices.Sorted(slices.Values(dirs))}}
	for {
		expanded := false
		for _, i := range largestFirst(nodes) {
			if len(nodes[i].dirs) == 1 {
				continue
			}
			// A node of several dirs always has a deeper prefix to split by, so this ends.
			children := nodes[i].children()
			if len(nodes)-1+len(children) > maxLines {
				continue
			}
			nodes = slices.Concat(nodes[:i], children, nodes[i+1:])
			expanded = true
			break
		}
		if !expanded {
			break
		}
	}

	lines := make([]string, 0, len(nodes))
	for _, n := range nodes {
		lines = append(lines, n.name(all))
	}
	return lines
}

// node is a set of test dirs under a common directory prefix.
type node struct {
	prefix string
	dirs   []string
}

// children splits n by the path element that follows its prefix.
func (n node) children() []node {
	var result []node
	index := map[string]int{}
	for _, dir := range n.dirs {
		prefix := childPrefix(n.prefix, dir)
		// Not necessarily adjacent: "bundle-x" sorts between "bundle" and "bundle/a".
		i, ok := index[prefix]
		if !ok {
			i = len(result)
			index[prefix] = i
			result = append(result, node{prefix: prefix})
		}
		result[i].dirs = append(result[i].dirs, dir)
	}
	return result
}

// childPrefix returns the prefix one path element deeper than parent that dir is under, or dir
// itself if it is parent.
func childPrefix(parent, dir string) string {
	if dir == parent {
		return dir
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(dir, parent), "/")
	first, _, _ := strings.Cut(rest, "/")
	return join(parent, first)
}

func (n node) name(all []string) string {
	if len(n.dirs) == 1 {
		return "TestAccept/" + n.dirs[0]
	}
	total := 0
	for _, dir := range all {
		if n.prefix == "" || dir == n.prefix || strings.HasPrefix(dir, n.prefix+"/") {
			total++
		}
	}
	count := fmt.Sprintf("%d of %d tests", len(n.dirs), total)
	if len(n.dirs) == total {
		count = fmt.Sprintf("all %d tests", total)
	}
	return "TestAccept/" + join(n.prefix, "{"+count+"}")
}

// largestFirst returns the indexes of nodes from the most dirs to the fewest.
func largestFirst(nodes []node) []int {
	order := make([]int, len(nodes))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return len(nodes[b].dirs) - len(nodes[a].dirs) })
	return order
}

func join(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "/" + name
}

func details(summary, body string) string {
	return "<details><summary>" + summary + "</summary>\n\n" + body + "\n</details>\n\n"
}

func fence(lang, text string) string {
	return "```" + lang + "\n" + text + "```\n"
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
