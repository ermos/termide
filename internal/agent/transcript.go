package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
)

// transcript reads token usage incrementally from a Claude Code session log.
type transcript struct {
	path    string
	offset  int64
	lastID  string
	lastOut int
	context int
	output  int
}

type transcriptLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		ID    string `json:"id"`
		Usage struct {
			Input         int `json:"input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
			Output        int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

func (t *transcript) refresh() {
	if t.path == "" {
		return
	}
	f, err := os.Open(t.path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return
	}
	r := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return // a partial last line is read again next time
		}
		t.offset += int64(len(line))
		if bytes.Contains(line, []byte(`"assistant"`)) {
			t.add(line)
		}
	}
}

func (t *transcript) add(raw []byte) {
	var l transcriptLine
	if json.Unmarshal(raw, &l) != nil || l.Type != "assistant" || l.IsSidechain {
		return
	}
	u := l.Message.Usage
	total := u.Input + u.CacheCreation + u.CacheRead
	if total == 0 {
		return
	}
	// One API message spans several lines, each repeating its usage.
	if l.Message.ID == t.lastID {
		t.output -= t.lastOut
	}
	t.lastID, t.lastOut = l.Message.ID, u.Output
	t.output += u.Output
	t.context = total + u.Output
}
