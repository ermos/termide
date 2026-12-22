package vt

import "unicode/utf8"

type state uint8

const (
	ground state = iota
	escape
	escapeInter
	csi
	osc
	ignoreString // DCS, APC, PM and SOS, whose content is not used
	stringEscape // ESC inside a string, which normally introduces ST
)

const (
	maxParams = 32
	maxOSC    = 1 << 20
)

// param is a CSI parameter. Sub parameters (4:3) have sub set.
type param struct {
	value int // -1 when omitted
	sub   bool
}

type parser struct {
	state   state
	inOSC   bool
	private byte // one of < = > ? or 0
	inter   byte
	params  []param
	started bool
	osc     []byte
	utf8    [4]byte
	utf8Len int
}

func (t *Terminal) parse(data []byte) {
	p := &t.parser
	for i := 0; i < len(data); i++ {
		b := data[i]
		if p.state == ground && b >= 0x80 || p.utf8Len > 0 {
			if t.decode(b) {
				continue
			}
		}
		// These act anywhere in the stream, except that strings swallow controls.
		if p.state != osc && p.state != ignoreString && p.state != stringEscape {
			switch {
			case b == 0x1b:
				p.state, p.private, p.inter = escape, 0, 0
				continue
			case b == 0x18 || b == 0x1a:
				p.state = ground
				continue
			case b < 0x20:
				t.control(b)
				continue
			}
		}
		switch p.state {
		case ground:
			if b != 0x7f {
				t.print(rune(b))
			}
		case escape:
			t.escape(b)
		case escapeInter:
			t.charset(p.inter, b)
			p.state = ground
		case csi:
			t.csiByte(b)
		case osc, ignoreString:
			switch {
			case b == 0x1b:
				p.inOSC = p.state == osc
				p.state = stringEscape
			case b == 0x07 && p.state == osc:
				p.state = ground
				t.osc(string(p.osc))
			case b == 0x18 || b == 0x1a:
				p.state = ground
			case p.state == osc && len(p.osc) < maxOSC:
				p.osc = append(p.osc, b)
			}
		case stringEscape:
			p.state = ground
			if p.inOSC {
				t.osc(string(p.osc))
			}
			if b != '\\' {
				p.state, p.private, p.inter = escape, 0, 0
				i-- // the string was cut short by a new sequence
			}
		}
	}
}

// decode feeds one byte of a UTF-8 sequence. It returns false when the byte is
// not part of one and must be processed normally.
func (t *Terminal) decode(b byte) bool {
	p := &t.parser
	if p.utf8Len > 0 && b&0xc0 != 0x80 {
		p.utf8Len = 0
		t.print(utf8.RuneError)
		if b < 0x80 {
			return false
		}
	}
	p.utf8[p.utf8Len] = b
	p.utf8Len++
	seq := p.utf8[:p.utf8Len]
	if !utf8.FullRune(seq) {
		return true
	}
	r, _ := utf8.DecodeRune(seq)
	p.utf8Len = 0
	t.print(r)
	return true
}

func (t *Terminal) escape(b byte) {
	p := &t.parser
	p.state = ground
	switch b {
	case '[':
		p.state, p.private, p.inter, p.started = csi, 0, 0, false
		p.params = p.params[:0]
	case ']':
		p.state, p.osc = osc, p.osc[:0]
	case 'P', '_', '^', 'X':
		p.state = ignoreString
	case '(', ')', '*', '+', '#', ' ', '%':
		p.state, p.inter = escapeInter, b
	case '7':
		t.saveCursor()
	case '8':
		t.restoreCursor()
	case 'D':
		t.lineFeed()
	case 'E':
		t.cur.x = 0
		t.lineFeed()
	case 'H':
		t.tabs[t.cur.x] = true
	case 'M':
		t.reverseIndex()
	case 'c':
		t.reset()
	case '=':
		t.modes.appKeypad = true
	case '>':
		t.modes.appKeypad = false
	}
}

func (t *Terminal) csiByte(b byte) {
	p := &t.parser
	switch {
	case b >= '0' && b <= '9':
		if !p.started {
			p.params = append(p.params, param{value: -1})
			p.started = true
		}
		last := &p.params[len(p.params)-1]
		last.value = min(max(last.value, 0)*10+int(b-'0'), 1<<20)
	case b == ';' || b == ':':
		if !p.started {
			p.params = append(p.params, param{value: -1})
		}
		if len(p.params) < maxParams {
			p.params = append(p.params, param{value: -1, sub: b == ':'})
		}
		p.started = true
	case b >= '<' && b <= '?':
		p.private = b
	case b >= 0x20 && b <= 0x2f:
		p.inter = b
	case b >= 0x40 && b <= 0x7e:
		p.state = ground
		t.dispatch(b)
	default:
		p.state = ground
	}
}

// arg returns the i-th parameter, or def when it is omitted or zero.
func (t *Terminal) arg(i, def int) int {
	if i < len(t.parser.params) && t.parser.params[i].value > 0 {
		return t.parser.params[i].value
	}
	return def
}
