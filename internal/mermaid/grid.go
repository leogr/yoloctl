package mermaid

import (
	"bytes"
	"io"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type gridHeader struct {
	Bytes   int `json:"bytes"`
	Rows    int `json:"rows"`
	Columns int `json:"columns"`
}

type gridChunk struct {
	ID     uint64 `json:"id"`
	Offset int    `json:"offset"`
	Data   []byte `json:"data"`
}

// Chunk data is base64 in JSON. Leave room for the envelope and split even a
// single very long row. UTF-8 is verified only after every byte has arrived.
const gridChunkBytes = (maxResponse - 1024) / 4 * 3

func verifyGrid(text string, method ansi.Method) Result {
	if !validDrawing(text) {
		return Result{Status: Failed}
	}
	lines := strings.Split(text, "\n")
	return Result{Status: OK, Lines: lines, Columns: drawingColumns(lines, method)}
}

func writeWorkerReply(out io.Writer, reply response, natural bool) error {
	if tile := reply.Result.raster; tile != nil {
		reply.Raster = &tile.header
		reply.Result = Result{Status: OK}
		if err := writeFrame(out, reply, maxResponse); err != nil {
			return err
		}
		_, err := io.Copy(out, bytes.NewReader(tile.png))
		return err
	}
	if !natural || reply.Result.Status != OK {
		return writeFrame(out, reply, maxResponse)
	}
	drawing := []byte(strings.Join(reply.Result.Lines, "\n"))
	reply.Grid = &gridHeader{len(drawing), len(reply.Result.Lines), reply.Result.Columns}
	reply.Result = Result{Status: OK}
	if err := writeFrame(out, reply, maxResponse); err != nil {
		return err
	}
	for offset := 0; offset < len(drawing); {
		end := min(len(drawing), offset+gridChunkBytes)
		if err := writeFrame(out, gridChunk{reply.ID, offset, drawing[offset:end]}, maxResponse); err != nil {
			return err
		}
		offset = end
	}
	return nil
}

func readGrid(in io.Reader, reply response, method ansi.Method) (Result, error) {
	grid := reply.Grid
	if grid.Bytes <= 0 || grid.Bytes > MaxDrawing || grid.Rows <= 0 || grid.Rows > grid.Bytes+1 || grid.Columns < 0 ||
		reply.Result.Status != OK || len(reply.Result.Lines) != 0 || reply.Result.FittedTopDown || reply.Result.NeedCols != 0 {
		return Result{}, errProtocol
	}
	drawing := make([]byte, 0, grid.Bytes)
	for len(drawing) < grid.Bytes {
		frame, err := readFrame(in, maxResponse)
		var chunk gridChunk
		if err != nil || strictJSON(frame, &chunk) != nil || chunk.ID != reply.ID || chunk.Offset != len(drawing) ||
			len(chunk.Data) == 0 || len(chunk.Data) > grid.Bytes-len(drawing) {
			return Result{}, errProtocol
		}
		drawing = append(drawing, chunk.Data...)
	}
	result := verifyGrid(string(drawing), method)
	if result.Status != OK || len(result.Lines) != grid.Rows || result.Columns != grid.Columns {
		return Result{}, errProtocol
	}
	return result, nil
}
