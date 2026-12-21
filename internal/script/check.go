package script

import "unicode/utf8"

const sleepUnitError = `sleep requires a unit: use sleepMs(500) or sleep("1s") / sleep("500ms")`

// checkSource rejects static unitless sleep(<number>) calls before any step of the program
// executes, so a script that clicks Submit on line 1 and calls sleep(1) on line 2 does not
// run line 1 and leave the agent to retry the whole script. Dynamic arguments (variables)
// are still checked at call time in api.js.
func checkSource(src string) (line int, errMsg string) {
	s := jsScanner{src: src, line: 1}
	prevKind := tokOther
	prevWord := ""
	for {
		tok := s.next(prevKind, prevWord)
		if tok.kind == tokEOF {
			return 0, ""
		}
		if tok.kind == tokIdent && tok.text == "sleep" && prevKind != tokDot && prevWord != "function" {
			saved := s
			next := s.next(tokIdent, "sleep")
			if next.kind == tokDot && next.text == "?." {
				next = s.next(tokDot, "?.")
			}
			if next.kind == tokLParen {
				if s.startsWithUnitlessNumber() {
					return tok.line, sleepUnitError
				}
			}
			s = saved
		}
		prevKind, prevWord = tok.kind, tok.text
	}
}

type tokKind int

const (
	tokEOF tokKind = iota
	tokIdent
	tokNumber
	tokString
	tokDot
	tokLParen
	tokRParen
	tokCloseBracket // ]
	tokIncDec       // ++ or --
	tokOther
)

type jsToken struct {
	kind tokKind
	text string
	line int
}

type jsScanner struct {
	src        string
	pos        int
	line       int
	tmplBraces []int // nested brace depth for each active `${...}` in a template literal
}

func (s *jsScanner) skipSpaceAndComments() {
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			s.pos++
		case c == '\n':
			s.pos++
			s.line++
		case c == '/' && s.pos+1 < len(s.src) && s.src[s.pos+1] == '/':
			s.pos += 2
			for s.pos < len(s.src) && s.src[s.pos] != '\n' {
				s.pos++
			}
		case c == '/' && s.pos+1 < len(s.src) && s.src[s.pos+1] == '*':
			s.pos += 2
			for s.pos+1 < len(s.src) && !(s.src[s.pos] == '*' && s.src[s.pos+1] == '/') {
				if s.src[s.pos] == '\n' {
					s.line++
				}
				s.pos++
			}
			if s.pos+1 < len(s.src) {
				s.pos += 2
			} else {
				s.pos = len(s.src)
			}
		default:
			return
		}
	}
}

func regexFollows(prevKind tokKind, prevWord string) bool {
	switch prevKind {
	case tokNumber, tokString, tokRParen, tokCloseBracket, tokIncDec:
		return false
	case tokIdent:
		switch prevWord {
		case "return", "throw", "case", "in", "of", "typeof", "void", "delete", "new", "yield", "await", "else", "do":
			return true
		}
		return false
	default:
		return true
	}
}

func isIdentStart(r rune) bool {
	return r == '_' || r == '$' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r >= 0x80
}

func isIdentPart(r rune) bool {
	return isIdentStart(r) || (r >= '0' && r <= '9')
}

func (s *jsScanner) readString(quote byte) {
	s.pos++ // skip opening quote
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if c == '\\' {
			s.pos++
			if s.pos < len(s.src) {
				if s.src[s.pos] == '\n' {
					s.line++
				}
				s.pos++
			}
			continue
		}
		if c == '\n' {
			s.line++
		}
		s.pos++
		if c == quote {
			return
		}
	}
}

func (s *jsScanner) readTemplateTail() {
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if c == '\\' {
			s.pos++
			if s.pos < len(s.src) {
				if s.src[s.pos] == '\n' {
					s.line++
				}
				s.pos++
			}
			continue
		}
		if c == '$' && s.pos+1 < len(s.src) && s.src[s.pos+1] == '{' {
			s.pos += 2
			s.tmplBraces = append(s.tmplBraces, 0)
			return
		}
		if c == '\n' {
			s.line++
		}
		s.pos++
		if c == '`' {
			return
		}
	}
}

func (s *jsScanner) readRegex() {
	s.pos++ // skip opening '/'
	inClass := false
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if c == '\\' {
			s.pos++
			if s.pos < len(s.src) && s.src[s.pos] != '\n' {
				s.pos++
			}
			continue
		}
		if c == '\n' {
			return
		}
		if c == '[' {
			inClass = true
		} else if c == ']' {
			inClass = false
		} else if c == '/' && !inClass {
			s.pos++
			for s.pos < len(s.src) && ((s.src[s.pos] >= 'a' && s.src[s.pos] <= 'z') || (s.src[s.pos] >= 'A' && s.src[s.pos] <= 'Z')) {
				s.pos++
			}
			return
		}
		s.pos++
	}
}

func (s *jsScanner) readNumber() bool {
	start := s.pos
	if s.pos >= len(s.src) {
		return false
	}
	c := s.src[s.pos]
	if !(c >= '0' && c <= '9') && !(c == '.' && s.pos+1 < len(s.src) && s.src[s.pos+1] >= '0' && s.src[s.pos+1] <= '9') {
		return false
	}
	if c == '0' && s.pos+1 < len(s.src) {
		switch s.src[s.pos+1] {
		case 'x', 'X', 'b', 'B', 'o', 'O':
			s.pos += 2
			for s.pos < len(s.src) {
				b := s.src[s.pos]
				if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') || b == '_' {
					s.pos++
				} else {
					break
				}
			}
			if s.pos < len(s.src) && s.src[s.pos] == 'n' {
				s.pos++
			}
			return s.pos > start
		}
	}
	for s.pos < len(s.src) && ((s.src[s.pos] >= '0' && s.src[s.pos] <= '9') || s.src[s.pos] == '_') {
		s.pos++
	}
	if s.pos < len(s.src) && s.src[s.pos] == '.' {
		s.pos++
		for s.pos < len(s.src) && ((s.src[s.pos] >= '0' && s.src[s.pos] <= '9') || s.src[s.pos] == '_') {
			s.pos++
		}
	}
	if s.pos < len(s.src) && (s.src[s.pos] == 'e' || s.src[s.pos] == 'E') {
		s.pos++
		if s.pos < len(s.src) && (s.src[s.pos] == '+' || s.src[s.pos] == '-') {
			s.pos++
		}
		for s.pos < len(s.src) && ((s.src[s.pos] >= '0' && s.src[s.pos] <= '9') || s.src[s.pos] == '_') {
			s.pos++
		}
	}
	if s.pos < len(s.src) && s.src[s.pos] == 'n' {
		s.pos++
	}
	return s.pos > start
}

// startsWithUnitlessNumber reports whether the scanner (positioned right after `sleep(`)
// sees a numeric literal argument (optionally signed, or combined with numeric-only operators
// *, /, %, -, **). Expressions with `+` (which could concatenate a unit string like 1+"s")
// or variables are left to runtime validation.
func (s *jsScanner) startsWithUnitlessNumber() bool {
	s.skipSpaceAndComments()
	for s.pos < len(s.src) && (s.src[s.pos] == '+' || s.src[s.pos] == '-') {
		// Reject ++ / -- (invalid on a literal anyway)
		if s.pos+1 < len(s.src) && s.src[s.pos+1] == s.src[s.pos] {
			return false
		}
		s.pos++
		s.skipSpaceAndComments()
	}
	if !s.readNumber() {
		return false
	}
	s.skipSpaceAndComments()
	if s.pos >= len(s.src) {
		return false
	}
	switch s.src[s.pos] {
	case ')', ',', '*', '/', '%', '-':
		return true
	}
	return false
}

func (s *jsScanner) next(prevKind tokKind, prevWord string) jsToken {
	s.skipSpaceAndComments()
	if s.pos >= len(s.src) {
		return jsToken{kind: tokEOF, line: s.line}
	}
	line := s.line
	c := s.src[s.pos]
	switch {
	case c == '\'' || c == '"':
		s.readString(c)
		return jsToken{kind: tokString, line: line}
	case c == '`':
		s.pos++
		s.readTemplateTail()
		return jsToken{kind: tokString, line: line}
	case c == '{':
		if n := len(s.tmplBraces); n > 0 {
			s.tmplBraces[n-1]++
		}
		s.pos++
		return jsToken{kind: tokOther, text: "{", line: line}
	case c == '}':
		if n := len(s.tmplBraces); n > 0 {
			if s.tmplBraces[n-1] == 0 {
				s.tmplBraces = s.tmplBraces[:n-1]
				s.pos++
				s.readTemplateTail()
				return jsToken{kind: tokString, line: line}
			}
			s.tmplBraces[n-1]--
		}
		s.pos++
		return jsToken{kind: tokOther, text: "}", line: line}
	case c == '/' && regexFollows(prevKind, prevWord):
		s.readRegex()
		return jsToken{kind: tokString, line: line}
	case c == '?' && s.pos+1 < len(s.src) && s.src[s.pos+1] == '.':
		// Optional chaining `?.` (unless followed by a digit, which is ternary `? .5`).
		if s.pos+2 >= len(s.src) || s.src[s.pos+2] < '0' || s.src[s.pos+2] > '9' {
			s.pos += 2
			return jsToken{kind: tokDot, text: "?.", line: line}
		}
		s.pos++
		return jsToken{kind: tokOther, text: "?", line: line}
	case c == '.' && (s.pos+1 >= len(s.src) || s.src[s.pos+1] < '0' || s.src[s.pos+1] > '9'):
		s.pos++
		return jsToken{kind: tokDot, text: ".", line: line}
	case (c >= '0' && c <= '9') || (c == '.' && s.pos+1 < len(s.src) && s.src[s.pos+1] >= '0' && s.src[s.pos+1] <= '9'):
		s.readNumber()
		return jsToken{kind: tokNumber, line: line}
	case c == '(':
		s.pos++
		return jsToken{kind: tokLParen, text: "(", line: line}
	case c == ')':
		s.pos++
		return jsToken{kind: tokRParen, text: ")", line: line}
	case c == ']':
		s.pos++
		return jsToken{kind: tokCloseBracket, text: "]", line: line}
	case (c == '+' || c == '-') && s.pos+1 < len(s.src) && s.src[s.pos+1] == c:
		s.pos += 2
		return jsToken{kind: tokIncDec, line: line}
	}
	r, size := utf8.DecodeRuneInString(s.src[s.pos:])
	if isIdentStart(r) {
		start := s.pos
		s.pos += size
		for s.pos < len(s.src) {
			r2, sz2 := utf8.DecodeRuneInString(s.src[s.pos:])
			if !isIdentPart(r2) {
				break
			}
			s.pos += sz2
		}
		return jsToken{kind: tokIdent, text: s.src[start:s.pos], line: line}
	}
	s.pos += size
	return jsToken{kind: tokOther, line: line}
}
