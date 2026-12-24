package zerobus

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const utf8BOM = "\xef\xbb\xbf"

// ReadRecords splits a JSON array of objects, or a sequence of JSON objects
// (including JSON Lines), into one raw JSON value per record. Only whitespace
// may follow a top-level array. Values are not re-encoded, so numbers and key
// order reach the server unchanged. Like the SDK's unary client it only checks
// that each record is a JSON object; the server checks it against the table
// schema. One leading UTF-8 BOM is skipped, because some editors write one.
func ReadRecords(r io.Reader) ([]json.RawMessage, error) {
	rows, err := readRawRecords(r)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		if row[0] != '{' {
			return nil, fmt.Errorf("record %d is not a JSON object", i+1)
		}
	}
	return rows, nil
}

func readRawRecords(r io.Reader) ([]json.RawMessage, error) {
	br := bufio.NewReader(r)
	if prefix, err := br.Peek(len(utf8BOM)); err == nil && string(prefix) == utf8BOM {
		_, _ = br.Discard(len(utf8BOM))
	}
	dec := json.NewDecoder(br)
	first, err := peekNonSpace(br)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if first == '[' {
		var rows []json.RawMessage
		if err := dec.Decode(&rows); err != nil {
			return nil, fmt.Errorf("the input is not a valid JSON array: %w", err)
		}
		// Anything after the array would be dropped silently, so reject it.
		// Only whitespace may follow.
		_, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		// A token, a syntax error or a value cut short all mean content after
		// the array; only other errors come from reading the input.
		if _, syntax := errors.AsType[*json.SyntaxError](err); err != nil && !syntax && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("reading the input: %w", err)
		}
		return nil, errors.New("the input has content after the JSON array. Put all records in one array, or use one JSON object per line")
	}
	var rows []json.RawMessage
	for n := 1; ; n++ {
		var row json.RawMessage
		if err := dec.Decode(&row); errors.Is(err, io.EOF) {
			return rows, nil
		} else if err != nil {
			return nil, fmt.Errorf("record %d is not valid JSON: %w", n, err)
		}
		rows = append(rows, row)
	}
}

func peekNonSpace(br *bufio.Reader) (byte, error) {
	for {
		b, err := br.Peek(1)
		if err != nil {
			return 0, err
		}
		switch b[0] {
		case ' ', '\t', '\r', '\n':
			_, _ = br.ReadByte()
		default:
			return b[0], nil
		}
	}
}

// JSONArrayLen returns the byte length of the JSON array that joins rows, so the
// size is known without building the array.
func JSONArrayLen[T ~[]byte](rows []T) int {
	// The brackets take two bytes, and each record after the first adds a comma.
	n := 2
	for i, row := range rows {
		if i > 0 {
			n++
		}
		n += len(row)
	}
	return n
}
