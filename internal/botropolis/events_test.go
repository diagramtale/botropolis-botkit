// Reading the inbox's lines: whole up to largestLine, past it only for
// the event's own top-level ID and author.

package botropolis

import (
	"bufio"
	"io"
	"strings"
	"testing"
)

// author and planted are two accounts: the event's own author, and one a
// sender writes inside the event's content.
var (
	author  string = strings.Repeat("a", 40)
	planted string = strings.Repeat("b", 40)
)

// filler is a value long enough to put a line past largestLine.
var filler string = strings.Repeat("x", largestLine)

// TestReadLineReadsWholeUpToLargestLineAndOnlyScansPastIt reads lines at
// and just past largestLine, with and without their newline: whole up to
// it, past it scanned and none of it kept, the line after read whole.
func TestReadLineReadsWholeUpToLargestLineAndOnlyScansPastIt(test *testing.T) {
	var lengths []int = []int{0, 5, largestLine, largestLine + 1, largestLine + 200<<10}
	var ending string
	for _, ending = range []string{"\n", ""} {
		var each int
		for _, each = range lengths {
			var input string = strings.Repeat("x", each) + "\n" + "next" + ending
			var reader *bufio.Reader = bufio.NewReaderSize(strings.NewReader(input), 64<<10)
			var line []byte
			var oversized *topLevelScanner
			var err error
			if line, oversized, err = readLine(reader); err != nil {
				test.Fatal(err)
			}
			var wanted int = each
			if each > largestLine {
				wanted = 0
			}
			if (oversized != nil) != (each > largestLine) || len(line) != wanted {
				test.Fatalf("a line of %d read as %d bytes, oversized %v", each, len(line), oversized != nil)
			}
			if line, oversized, err = readLine(reader); err != nil || oversized != nil || string(line) != "next" {
				test.Fatalf("the next line read as %q, %v, %v", line, oversized != nil, err)
			}
			if _, _, err = readLine(reader); err != io.EOF {
				test.Fatalf("the end read as %v", err)
			}
		}
	}
	var oversized *topLevelScanner
	var err error
	_, oversized, err = readLine(bufio.NewReader(strings.NewReader(strings.Repeat("x", largestLine+1))))
	if err != nil || oversized == nil {
		test.Fatalf("a last line past largestLine with no newline read as %v, %v", oversized != nil, err)
	}
}

// oversizedFrom reads line, which must be past largestLine, as an
// oversized event.
func oversizedFrom(test *testing.T, line string) (InboxEvent, error) {
	test.Helper()
	var oversized *topLevelScanner
	var err error
	if _, oversized, err = readLine(bufio.NewReader(strings.NewReader(line + "\n"))); err != nil || oversized == nil {
		test.Fatalf("a line of %d bytes read as oversized %v, %v", len(line), oversized != nil, err)
	}
	return oversizedEvent(oversized)
}

// TestAnOversizedLineIsReadForItsOwnTopLevelIdentifierAndAuthor plants
// an "id" and a "from" in the content and the custom fields a sender
// writes, which print before the event's own, inside objects, arrays and
// strings, with escaped quotes; and puts megabytes before the event's own:
// only the top-level ones are read.
func TestAnOversizedLineIsReadForItsOwnTopLevelIdentifierAndAuthor(test *testing.T) {
	var nested string = `{"from":"` + planted + `","id":999999,"text":"\"id\":7 {[\\"}`
	var lines []string = []string{
		`{"content":` + nested + `,"from":"` + author + `","id":1234567890,"text":"` + filler + `"}`,
		`{"content":"` + filler + `","custom":[` + nested + `,{"id":5}],"from":"` + author + `","id":1234567890}`,
		` { "content" : {"x":"` + filler + `"} , "from" : "` + author + `" , "id" : 1234567890 } `,
	}
	var line string
	for _, line = range lines {
		var event InboxEvent
		var err error
		if event, err = oversizedFrom(test, line); err != nil {
			test.Fatal(err)
		}
		if event.Identifier != 1234567890 || event.From != author || event.Type != EventOversized {
			test.Fatalf("a line read as event %d from %q, %q", event.Identifier, event.From, event.Type)
		}
	}
}

// TestAnOversizedLineWithNoReadableIdentifierIsRefused refuses a line
// whose own "id" is missing, only nested, or which is no object, as not
// found; one whose own "id" or "from" is written twice, as written twice;
// and one whose "id" is zero, negative or no whole number, as unreadable.
func TestAnOversizedLineWithNoReadableIdentifierIsRefused(test *testing.T) {
	var said map[string]string = map[string]string{
		`{"content":{"id":4},"text":"` + filler + `"}`:                                      "its ID not found",
		`["id",4,"` + filler + `"]`:                                                         "its ID not found",
		`"id":4,"text":"` + filler + `"`:                                                    "its ID not found",
		`{"id":4,"text":"` + filler + `","id":5}`:                                           "its ID or author written twice",
		`{"id":4,"id":5,"from":"` + author + `","text":"` + filler + `"}`:                   "its ID or author written twice",
		`{"from":"` + author + `","from":"` + planted + `","id":4,"text":"` + filler + `"}`: "its ID or author written twice",
		`{"from":"` + author + `","from":"` + planted + `","text":"` + filler + `"}`:        "its ID or author written twice",
		`{"id":0,"text":"` + filler + `"}`:                                                  "its ID unreadable",
		`{"id":-4,"text":"` + filler + `"}`:                                                 "its ID unreadable",
		`{"id":"4","text":"` + filler + `"}`:                                                "its ID unreadable",
		`{"id":4.5,"text":"` + filler + `"}`:                                                "its ID unreadable",
	}
	var line string
	var why string
	for line, why = range said {
		var event InboxEvent
		var err error
		if event, err = oversizedFrom(test, line); err == nil || !strings.HasSuffix(err.Error(), why) {
			test.Fatalf("a line beginning %.30q read as event %d, refused with %v, not %q", line, event.Identifier, err, why)
		}
	}
}

// TestAnOversizedLinesAuthorIsTakenOnlyAsAnAccount leaves the author out
// when its own "from" is not an account ID.
func TestAnOversizedLinesAuthorIsTakenOnlyAsAnAccount(test *testing.T) {
	var authors []string = []string{`"someone"`, `"` + author + `a"`, `"` + strings.Repeat("A", 40) + `"`, `7`, `{"from":"` + author + `"}`}
	var each string
	for _, each = range authors {
		var event InboxEvent
		var err error
		if event, err = oversizedFrom(test, `{"from":`+each+`,"id":4,"text":"`+filler+`"}`); err != nil || event.Identifier != 4 {
			test.Fatalf("a line from %s read as event %d, %v", each, event.Identifier, err)
		}
		if event.From != "" {
			test.Fatalf("a line from %s read as from %q", each, event.From)
		}
	}
}

// TestTheScannerKeepsTopLevelValuesWholeAndShort feeds lines byte by
// byte: a wanted key's value is kept as written, nested objects, arrays
// and strings in it whole, white space only between the top-level tokens
// dropped, and one past longestKept cut there; nothing is kept from a line
// that is no object, nor past the object's end, "-" standing for none.
func TestTheScannerKeepsTopLevelValuesWholeAndShort(test *testing.T) {
	var cases map[string]string = map[string]string{
		`{"id":{"a":5}}`:                           `{"a":5}`,
		`{"id":[5, 6],"x":1}`:                      `[5, 6]`,
		`{ "x" : "a\\" , "id" : 7 }`:               `7`,
		`{"x":"\"id\":8,","id":"9\"}"}`:            `"9\"}"`,
		`{"id":"` + strings.Repeat("9", 99) + `"}`: `"` + strings.Repeat("9", longestKept),
		`x,"id":4}`:                                `-`,
		`{"x":1}{,"id":5}`:                         `-`,
	}
	var line string
	var want string
	for line, want = range cases {
		var scanner *topLevelScanner = newTopLevelScanner("id")
		var each int
		for each = range len(line) {
			scanner.feed([]byte{line[each]})
		}
		var kept []byte
		var found bool
		kept, found = scanner.values["id"]
		if (want == "-" && found) || (want != "-" && string(kept) != want) || scanner.repeated {
			test.Fatalf("%s kept %q, repeated %v", line, kept, scanner.repeated)
		}
	}
}
