// Reading the inbox's lines: whole up to largestLine, only the head past it.

package botropolis

import (
	"bufio"
	"io"
	"strings"
	"testing"
)

// TestReadLineReadsWholeUpToLargestLineAndOnlyTheHeadPastIt reads lines
// at and just past largestLine, with and without their newline: whole up
// to it, only the head past it, the line after read whole.
func TestReadLineReadsWholeUpToLargestLineAndOnlyTheHeadPastIt(test *testing.T) {
	var lengths []int = []int{0, 5, largestLine, largestLine + 1, largestLine + 200<<10}
	var ending string
	for _, ending = range []string{"\n", ""} {
		var each int
		for _, each = range lengths {
			var input string = strings.Repeat("x", each) + "\n" + "next" + ending
			var reader *bufio.Reader = bufio.NewReaderSize(strings.NewReader(input), 64<<10)
			var line []byte
			var oversized bool
			var err error
			if line, oversized, err = readLine(reader); err != nil {
				test.Fatal(err)
			}
			var wanted int = each
			if each > largestLine {
				wanted = oversizedHead
			}
			if oversized != (each > largestLine) || len(line) != wanted {
				test.Fatalf("a line of %d read as %d bytes, oversized %v", each, len(line), oversized)
			}
			if line, oversized, err = readLine(reader); err != nil || oversized || string(line) != "next" {
				test.Fatalf("the next line read as %q, %v, %v", line, oversized, err)
			}
			if _, _, err = readLine(reader); err != io.EOF {
				test.Fatalf("the end read as %v", err)
			}
		}
	}
	var head []byte
	var oversized bool
	var err error
	head, oversized, err = readLine(bufio.NewReader(strings.NewReader(strings.Repeat("x", largestLine+1))))
	if err != nil || !oversized || len(head) != oversizedHead {
		test.Fatalf("a last line past largestLine with no newline read as %d bytes, %v, %v", len(head), oversized, err)
	}
}
