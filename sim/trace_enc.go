package sim

import (
	"strconv"
	"unicode/utf8"
)

const bslash = 0x5c

const hexDigits = "0123456789abcdef"

// appendEvent e'yi json.Marshal ile bayt-özdeş biçimde (alan sırası, omitempty,
// HTML kaçışı, U+2028/2029, geçersiz UTF-8 -> U+FFFD escape) b'ye ekler. newline eklemez.
func appendEvent(b []byte, e *Event) []byte {
	b = append(b, `{"t_ms":`...)
	b = strconv.AppendInt(b, e.TMs, 10)
	b = appendUintField(b, `,"node":`, e.Node)
	b = append(b, `,"kind":`...)
	b = appendJSONString(b, e.Kind)
	b = appendUintField(b, `,"from":`, e.From)
	b = appendUintField(b, `,"to":`, e.To)
	b = appendUintField(b, `,"id":`, e.ID)
	b = appendStrField(b, `,"msg":`, e.Msg)
	b = appendUintField(b, `,"term":`, e.Term)
	b = appendUintField(b, `,"index":`, e.Index)
	b = appendUintField(b, `,"commit":`, e.Commit)
	b = appendUintField(b, `,"vote":`, e.Vote)
	b = appendStrField(b, `,"note":`, e.Note)
	return append(b, '}')
}

func appendUintField(b []byte, key string, v uint64) []byte {
	if v == 0 {
		return b
	}
	b = append(b, key...)
	return strconv.AppendUint(b, v, 10)
}

func appendStrField(b []byte, key, s string) []byte {
	if s == "" {
		return b
	}
	b = append(b, key...)
	return appendJSONString(b, s)
}

// appendJSONString encoding/json'ın escapeHTML=true davranışını izler.
func appendJSONString(b []byte, s string) []byte {
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != bslash && c != '<' && c != '>' && c != '&' {
				i++
				continue
			}
			b = append(b, s[start:i]...)
			switch c {
			case '"', bslash:
				b = append(b, bslash, c)
			case '\b':
				b = append(b, bslash, 'b')
			case '\f':
				b = append(b, bslash, 'f')
			case '\n':
				b = append(b, bslash, 'n')
			case '\r':
				b = append(b, bslash, 'r')
			case '\t':
				b = append(b, bslash, 't')
			default: // <0x20, '<', '>', '&'
				b = append(b, bslash, 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xf])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b = append(b, s[start:i]...)
			b = append(b, `�`...)
			i += size
			start = i
			continue
		}
		if r == 0x2028 || r == 0x2029 {
			b = append(b, s[start:i]...)
			b = append(b, bslash, 'u', '2', '0', '2', hexDigits[r&0xf])
			i += size
			start = i
			continue
		}
		i += size
	}
	b = append(b, s[start:]...)
	return append(b, '"')
}
