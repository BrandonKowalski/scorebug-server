package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"
)

const (
	pushHost     = "https://fastcast.semfs.engsvc.go.com/public/websockethost"
	pingEvery    = 20 * time.Second
	pingTimeout  = 10 * time.Second
	maxReply     = 16 << 20
	replyTimeout = 15 * time.Second
)

type envelope struct {
	Op      string `json:"op"`
	SID     string `json:"sid,omitempty"`
	Topic   string `json:"tc,omitempty"`
	Code    int    `json:"rc,omitempty"`
	Mid     int64  `json:"mid,omitempty"`
	Payload string `json:"pl,omitempty"`
}

func fetch(ctx context.Context, address string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, replyTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	reply, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", request.URL.Host, reply.Status)
	}
	return io.ReadAll(io.LimitReader(reply.Body, maxReply))
}

func unwrap(data []byte) ([]byte, error) {
	var outer struct {
		Compressed int             `json:"~c"`
		Payload    json.RawMessage `json:"pl"`
	}
	if json.Unmarshal(data, &outer) != nil || outer.Payload == nil {
		return data, nil
	}
	var text string
	if json.Unmarshal(outer.Payload, &text) != nil {
		return outer.Payload, nil
	}
	if outer.Compressed == 0 {
		return []byte(text), nil
	}
	packed, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, err
	}
	reader, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, maxReply))
}

func followPush(ctx context.Context, topic string, publish func(*Board)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	data, err := fetch(ctx, pushHost)
	if err != nil {
		return err
	}
	var host struct {
		IP    string `json:"ip"`
		Port  int    `json:"securePort"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &host); err != nil {
		return err
	}
	address := fmt.Sprintf("wss://%s:%d/FastcastService/pubsub/profiles/12000?TrafficManager-Token=%s", host.IP, host.Port, url.QueryEscape(host.Token))
	dialing, done := context.WithTimeout(ctx, replyTimeout)
	defer done()
	socket, _, err := websocket.Dial(dialing, address, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: exactHeaders{http.DefaultTransport}},
	})
	if err != nil {
		return dialError(err)
	}
	defer socket.CloseNow()
	socket.SetReadLimit(maxReply)
	go keepAlive(ctx, cancel, socket)

	session := pushSession{socket: socket, topic: topic, publish: publish}
	if err := session.send(ctx, envelope{Op: "C"}); err != nil {
		return err
	}
	for {
		_, data, err := socket.Read(ctx)
		if err != nil {
			return err
		}
		var message envelope
		if err := json.Unmarshal(data, &message); err != nil {
			return err
		}
		if err := session.handle(ctx, message); err != nil {
			return err
		}
	}
}

type exactHeaders struct {
	next http.RoundTripper
}

func (e exactHeaders) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	for _, name := range []string{"Key", "Version", "Extensions", "Protocol"} {
		if values, found := request.Header["Sec-Websocket-"+name]; found {
			delete(request.Header, "Sec-Websocket-"+name)
			request.Header["Sec-WebSocket-"+name] = values
		}
	}
	return e.next.RoundTrip(request)
}

func dialError(err error) error {
	if failed, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Errorf("push connection failed: %w", failed.Err)
	}
	return errors.New("push connection was refused")
}

func keepAlive(ctx context.Context, cancel context.CancelFunc, socket *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pingEvery):
		}
		ping, done := context.WithTimeout(ctx, pingTimeout)
		err := socket.Ping(ping)
		done()
		if err != nil {
			cancel()
			return
		}
	}
}

type pushSession struct {
	socket  *websocket.Conn
	topic   string
	publish func(*Board)
	board   map[string]any
	last    int64
}

func (s *pushSession) send(ctx context.Context, message envelope) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	return s.socket.Write(ctx, websocket.MessageText, data)
}

func (s *pushSession) handle(ctx context.Context, message envelope) error {
	switch message.Op {
	case "C":
		if message.SID == "" {
			return errors.New("push refused the session")
		}
		return s.send(ctx, envelope{Op: "S", SID: message.SID, Topic: s.topic})
	case "S":
		if message.Code != http.StatusOK {
			return fmt.Errorf("push has no topic %s", s.topic)
		}
	case "H":
		return s.load(ctx, message)
	case "P", "R", "I":
		return s.update(message)
	}
	return nil
}

func (s *pushSession) load(ctx context.Context, message envelope) error {
	data, err := fetch(ctx, message.Payload)
	if err != nil {
		return err
	}
	if data, err = unwrap(data); err != nil {
		return err
	}
	s.board = nil
	if err := json.Unmarshal(data, &s.board); err != nil {
		return err
	}
	if _, ok := s.board["events"].([]any); !ok {
		return errors.New("snapshot has no games")
	}
	s.last = message.Mid
	return s.emit()
}

func (s *pushSession) update(message envelope) error {
	if s.board == nil || message.Mid <= s.last {
		return nil
	}
	if message.Mid != s.last+1 {
		return fmt.Errorf("missed %d updates", message.Mid-s.last-1)
	}
	s.last = message.Mid
	if message.Op == "I" {
		return nil
	}
	data, err := unwrap([]byte(message.Payload))
	if err != nil {
		return err
	}
	var operations []Operation
	if err := json.Unmarshal(data, &operations); err != nil {
		return err
	}
	if err := applyAll(s.board, operations); err != nil {
		return err
	}
	return s.emit()
}

func (s *pushSession) emit() error {
	data, err := json.Marshal(s.board)
	if err != nil {
		return err
	}
	board, err := parseBoard(data)
	if err != nil {
		return err
	}
	s.publish(board)
	return nil
}
