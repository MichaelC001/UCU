package l10n

import "strings"

// parseStrings reads a Localizable.strings file: "key" = "value"; pairs with C escapes, and
// /* */ and // comments.
func parseStrings(s string) map[string]string {
	out := map[string]string{}
	var parts []string
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 4
		case strings.HasPrefix(s[i:], "//"):
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				return out
			}
			i += end + 1
		case s[i] == '"':
			str, n := quoted(s[i+1:])
			parts = append(parts, str)
			i += n + 1
		case s[i] == ';':
			if len(parts) == 2 {
				out[parts[0]] = parts[1]
			}
			parts = parts[:0]
			i++
		default:
			i++
		}
	}
	return out
}

// quoted reads a string up to its closing quote; n counts the bytes read, the quote included.
func quoted(s string) (string, int) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			return b.String(), i + 1
		case '\\':
			if i+1 < len(s) {
				i++
				switch s[i] {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				case 'r':
					b.WriteByte('\r')
				default:
					b.WriteByte(s[i])
				}
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), len(s)
}
