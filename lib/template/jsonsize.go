package template

// Approximate heap kept alive by decoding JSON into map[string]any and []any, measured with Go's
// encoding/json: an empty map costs about 70 bytes, its first entry about 300 and later entries
// about 80 each, an array element about 40, and strings and numbers about their own length.
const (
	decodedObjectSize       = 70
	decodedFirstEntrySize   = 300
	decodedObjectEntrySize  = 80
	decodedArrayElementSize = 40
)

type jsonFrame struct {
	object   bool
	hasChild bool
}

// estimateDecodedJSONSize sizes what decoding s will keep in memory from its structure, so deeply
// nested or tiny values are charged for their real cost rather than for their text length.
func estimateDecodedJSONSize(s string) int {
	size := len(s)
	var stack []jsonFrame
	inString, escaped := false, false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}

		switch c {
		case ' ', '\n', '\t', '\r', ',', ':', '}', ']':
		default:
			if n := len(stack); n > 0 && !stack[n-1].object && !stack[n-1].hasChild {
				stack[n-1].hasChild = true
				size += decodedArrayElementSize
			}
		}

		switch c {
		case '"':
			inString = true
		case '{':
			size += decodedObjectSize
			stack = append(stack, jsonFrame{object: true})
		case '[':
			stack = append(stack, jsonFrame{})
		case '}', ']':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case ':':
			if n := len(stack); n > 0 && !stack[n-1].hasChild {
				stack[n-1].hasChild = true
				size += decodedFirstEntrySize
			} else {
				size += decodedObjectEntrySize
			}
		case ',':
			if n := len(stack); n > 0 && !stack[n-1].object {
				size += decodedArrayElementSize
			}
		}
	}
	return size
}
