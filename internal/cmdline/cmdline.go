package cmdline

import (
	"errors"
	"strings"
)

// Split breaks a command line into words with systemd's quoting: single
// quotes are literal, double quotes honour \\ \" \' \n \t \$, and a backslash
// escapes the next character outside quotes. $ and % stay literal.
func Split(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; r {
		case ' ', '\t', '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case '\'':
			inWord = true
			i++
			for ; i < len(rs) && rs[i] != '\''; i++ {
				cur.WriteRune(rs[i])
			}
			if i == len(rs) {
				return nil, errors.New("unterminated single quote")
			}
		case '"':
			inWord = true
			i++
			for ; i < len(rs) && rs[i] != '"'; i++ {
				if rs[i] != '\\' {
					cur.WriteRune(rs[i])
					continue
				}
				i++
				if i == len(rs) {
					break
				}
				switch rs[i] {
				case 'n':
					cur.WriteByte('\n')
				case 't':
					cur.WriteByte('\t')
				case '\\', '"', '\'', '$':
					cur.WriteRune(rs[i])
				default:
					cur.WriteByte('\\')
					cur.WriteRune(rs[i])
				}
			}
			if i >= len(rs) {
				return nil, errors.New("unterminated double quote")
			}
		case '\\':
			i++
			if i == len(rs) {
				return nil, errors.New("trailing backslash")
			}
			inWord = true
			cur.WriteRune(rs[i])
		default:
			inWord = true
			cur.WriteRune(r)
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	if len(words) == 0 {
		return nil, errors.New("empty command")
	}
	return words, nil
}
