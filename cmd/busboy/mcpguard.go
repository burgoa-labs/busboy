package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SDK's stdio connection ends the whole session on the first line it can't
// decode, so one stray line from a client (not JSON, a truncated object, an
// empty batch) used to kill busboy mcp. mcpStdio answers such a line with a
// JSON-RPC error (id null) and drops it; everything else reaches the SDK as is.

// lockedWriter serializes whole writes; the SDK writes one message per Write.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (l *lockedWriter) Close() error { return nil }

// maxMCPLine matches the SDK's default frame limit.
const maxMCPLine = mcp.DefaultMaxLineLength

// mcpFrameError says why the SDK would reject a line: -32700 (not JSON) or
// -32600 (not a JSON-RPC message), or 0 when it decodes.
func mcpFrameError(line []byte) (int, string) {
	if len(line) > maxMCPLine {
		return -32600, "message too long"
	}
	if !json.Valid(line) {
		return -32700, "Parse error"
	}
	var batch []json.RawMessage
	if json.Unmarshal(line, &batch) == nil {
		if len(batch) == 0 {
			return -32600, "Invalid Request: empty batch"
		}
		for _, raw := range batch {
			if _, err := jsonrpc.DecodeMessage(raw); err != nil {
				return -32600, "Invalid Request: " + err.Error()
			}
		}
		return 0, ""
	}
	if _, err := jsonrpc.DecodeMessage(line); err != nil {
		return -32600, "Invalid Request: " + err.Error()
	}
	return 0, ""
}

// guardMCPLines copies newline-delimited frames from in to the returned reader,
// answering bad ones on out instead of passing them on.
func guardMCPLines(in io.Reader, out io.Writer) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		defer recordGoroutinePanic()
		br := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := br.ReadBytes('\n')
			if t := bytes.TrimSpace(line); len(t) > 0 {
				if code, msg := mcpFrameError(t); code != 0 {
					b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": code, "message": msg}})
					fmt.Fprintf(out, "%s\n", b)
				} else if _, werr := pw.Write(append(t, '\n')); werr != nil {
					return
				}
			}
			if err != nil {
				if err == io.EOF {
					pw.Close()
				} else {
					pw.CloseWithError(err)
				}
				return
			}
		}
	}()
	return pr
}

// mcpStdio is the stdio transport with the line guard in front.
func mcpStdio(in io.Reader, out io.Writer) mcp.Transport {
	lw := &lockedWriter{w: out}
	return &mcp.IOTransport{Reader: guardMCPLines(in, lw), Writer: lw}
}
