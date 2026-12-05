package resource

import (
	"fmt"
	"strings"
)

const (
	diffContext = 3
	maxLCSCells = 1_000_000
)

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

func unifiedDiff(oldName, newName string, oldBytes, newBytes []byte) string {
	oldLines := splitDiffLines(oldBytes)
	newLines := splitDiffLines(newBytes)
	ops := diffOps(oldLines, newLines)

	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s", oldName, newName)

	i := 0
	for i < len(ops) {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		start := max(0, i-diffContext)
		end := i
		for end < len(ops) {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			gap := end
			for gap < len(ops) && ops[gap].kind == ' ' {
				gap++
			}
			if gap < len(ops) && gap-end <= 2*diffContext {
				end = gap
				continue
			}
			end = min(len(ops), end+diffContext)
			break
		}
		writeHunk(&out, ops, start, end)
		i = end
	}
	return out.String()
}

func splitDiffLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	lines := strings.SplitAfter(string(b), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func diffOps(a, b []string) []diffOp {
	if len(a) == 0 || len(b) == 0 || len(a)*len(b) > maxLCSCells {
		ops := make([]diffOp, 0, len(a)+len(b))
		for _, line := range a {
			ops = append(ops, diffOp{kind: '-', line: line})
		}
		for _, line := range b {
			ops = append(ops, diffOp{kind: '+', line: line})
		}
		return ops
	}
	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	ops := make([]diffOp, 0, m+n)
	i, j := 0, 0
	for i < m && j < n {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{kind: ' ', line: a[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, diffOp{kind: '-', line: a[i]})
			i++
		default:
			ops = append(ops, diffOp{kind: '+', line: b[j]})
			j++
		}
	}
	for ; i < m; i++ {
		ops = append(ops, diffOp{kind: '-', line: a[i]})
	}
	for ; j < n; j++ {
		ops = append(ops, diffOp{kind: '+', line: b[j]})
	}
	return ops
}

func writeHunk(out *strings.Builder, ops []diffOp, start, end int) {
	oldStart, newStart := 1, 1
	for _, op := range ops[:start] {
		if op.kind != '+' {
			oldStart++
		}
		if op.kind != '-' {
			newStart++
		}
	}
	oldCount, newCount := 0, 0
	for _, op := range ops[start:end] {
		if op.kind != '+' {
			oldCount++
		}
		if op.kind != '-' {
			newCount++
		}
	}
	if oldCount == 0 {
		oldStart = 0
	}
	if newCount == 0 {
		newStart = 0
	}
	fmt.Fprintf(out, "\n@@ -%d,%d +%d,%d @@", oldStart, oldCount, newStart, newCount)
	for _, op := range ops[start:end] {
		out.WriteByte('\n')
		out.WriteByte(op.kind)
		line, hadNL := strings.CutSuffix(op.line, "\n")
		out.WriteString(line)
		if !hadNL {
			out.WriteString("\n\\ No newline at end of file")
		}
	}
}
