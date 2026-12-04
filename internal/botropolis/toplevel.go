// Reading an inbox line too long to keep for its own top-level "id" and
// "from" alone, byte by byte, never a search: a sender's `content` or
// `custom` may hold keys of the same names, nested.

package botropolis

// longestKept is the most of a wanted key or its value kept: an "id" or
// "from" longer than it is no event's.
const longestKept int = 64

// topLevelScanner reads a JSON object fed to it in pieces, keeping the
// values of its own top-level keys named in wanted, not those of an
// object or array inside it, and holding nothing else.
type topLevelScanner struct {
	// wanted names the top-level keys whose values are kept.
	wanted map[string]bool
	// started is true once the line's first byte but white space is read:
	// the object's opening brace, or anything else, which ends the reading.
	started bool
	// depth is how deep in objects and arrays the next byte is: 1 for the
	// top-level object's own keys and values.
	depth int
	// inString and escaped follow a string, so a brace, a quote or a
	// comma inside it is no structure.
	inString bool
	escaped  bool
	// readingKey is true while a top-level key is read, expectingKey while
	// one is due, after the brace or a comma.
	readingKey   bool
	expectingKey bool
	// key is the top-level key being read, or whose value is.
	key []byte
	// keeping is true while a wanted key's value is read into value.
	keeping bool
	value   []byte
	// values holds each wanted key's value as it was written; repeated
	// names a wanted key written more than once.
	values   map[string][]byte
	repeated bool
}

// newTopLevelScanner reads for the values of the top-level keys named.
func newTopLevelScanner(names ...string) *topLevelScanner {
	var wanted map[string]bool = make(map[string]bool, len(names))
	var name string
	for _, name = range names {
		wanted[name] = true
	}
	return &topLevelScanner{wanted: wanted, values: make(map[string][]byte)}
}

// feed reads the next piece of the line.
func (scanner *topLevelScanner) feed(piece []byte) {
	var each byte
	for _, each = range piece {
		scanner.read(each)
	}
}

// keep adds one byte to the key or value read, past longestKept marking
// it too long to be wanted.
func keep(kept []byte, each byte) []byte {
	if len(kept) > longestKept {
		return kept
	}
	return append(kept, each)
}

// read reads one byte.
func (scanner *topLevelScanner) read(each byte) {
	if !scanner.started {
		switch each {
		case ' ', '\t', '\r', '\n':
		case '{':
			scanner.started = true
			scanner.depth = 1
			scanner.expectingKey = true
		default:
			scanner.started = true
		}
		return
	}
	if scanner.depth == 0 {
		return
	}
	if scanner.inString {
		scanner.readInString(each)
		return
	}
	switch each {
	case '"':
		scanner.inString = true
		if scanner.expectingKey {
			scanner.readingKey = true
			scanner.expectingKey = false
			scanner.key = scanner.key[:0]
			return
		}
	case '{', '[':
		scanner.depth++
	case '}', ']':
		scanner.depth--
		if scanner.depth == 0 {
			scanner.endValue()
			return
		}
	case ':':
		if scanner.depth == 1 {
			scanner.keeping = scanner.wanted[string(scanner.key)]
			scanner.value = scanner.value[:0]
			return
		}
	case ',':
		if scanner.depth == 1 {
			scanner.endValue()
			scanner.expectingKey = true
			return
		}
	case ' ', '\t', '\r', '\n':
		if scanner.depth == 1 {
			return
		}
	}
	if scanner.keeping {
		scanner.value = keep(scanner.value, each)
	}
}

// readInString reads one byte inside a string: a top-level key's, or any
// other.
func (scanner *topLevelScanner) readInString(each byte) {
	var ends bool = !scanner.escaped && each == '"'
	scanner.escaped = !scanner.escaped && each == '\\'
	scanner.inString = !ends
	if scanner.readingKey {
		if ends {
			scanner.readingKey = false
		} else {
			scanner.key = keep(scanner.key, each)
		}
		return
	}
	if scanner.keeping {
		scanner.value = keep(scanner.value, each)
	}
}

// endValue ends a top-level value, keeping it when its key is wanted.
func (scanner *topLevelScanner) endValue() {
	if !scanner.keeping {
		return
	}
	scanner.keeping = false
	var name string = string(scanner.key)
	var seen bool
	_, seen = scanner.values[name]
	scanner.repeated = scanner.repeated || seen
	scanner.values[name] = append([]byte(nil), scanner.value...)
}
