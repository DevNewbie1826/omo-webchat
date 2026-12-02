package privhelper

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func readFrame(reader *bufio.Reader) (privproto.Response, error) {
	line, err := readLine(reader)
	if err != nil {
		return privproto.Response{}, err
	}
	response, err := decodeStrict[privproto.Response](line)
	if err != nil {
		return privproto.Response{}, &ProtocolError{Err: err}
	}
	return response, nil
}

func readLine(reader *bufio.Reader) ([]byte, error) {
	line := make([]byte, 0, 1024)
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(line)+len(chunk) > privproto.MaxFrameBytes {
			return nil, &ProtocolError{Err: errors.New("response exceeds maximum frame size")}
		}
		line = append(line, chunk...)
		switch {
		case err == nil:
			return line[:len(line)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			if errors.Is(err, io.EOF) && len(line) > 0 {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
}

func decodeStrict[Value any](data []byte) (Value, error) {
	var value Value
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return value, errors.New("trailing data after JSON value")
		}
		return value, err
	}
	return value, nil
}

func decodeEvent(data []byte) (privproto.Event, error) {
	event, err := decodeStrict[privproto.Event](data)
	if err != nil {
		return privproto.Event{}, &ProtocolError{Err: err}
	}
	if event.Event == "" || len(event.Data) == 0 {
		return privproto.Event{}, &ProtocolError{Err: errors.New("event frame is incomplete")}
	}
	return event, nil
}
