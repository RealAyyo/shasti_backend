// Command load exercises a separate local SHASTI stack. It creates persistent
// fixtures in the *_load database, never dropping or truncating existing rows.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
)

func main() {
	games := flag.Int("games", 1000, "simultaneous two-player games")
	turns := flag.Int("turns", 1, "opening half-moves per game before resignation (1–6)")
	workers := flag.Int("workers", 64, "parallel requests per HTTP phase")
	apiPort := flag.Int("api-port", 18080, "local backend port")
	wsPort := flag.Int("ws-port", 18000, "local Centrifugo port")
	flag.Parse()
	if *games < 1 || *workers < 1 {
		log.Fatal("games and workers must be positive")
	}
	if *turns < 1 || *turns > 6 {
		log.Fatal("turns must be between 1 and 6")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConnsPerHost = *workers * 2
	transport.MaxIdleConns = *workers * 2
	bench := &benchmark{
		api: fmt.Sprintf("http://127.0.0.1:%d/v1/", *apiPort),
		ws:  fmt.Sprintf("ws://127.0.0.1:%d/connection/websocket", *wsPort),
		http: &http.Client{
			Timeout: 12 * time.Second, Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		workers: *workers,
	}
	if err := bench.run(ctx, *games, *turns); err != nil {
		log.Fatal(err)
	}
}

type benchmark struct {
	api, ws string
	http    *http.Client
	workers int
	readers sync.WaitGroup
}

type player struct {
	id, token string
	updates   chan publication
	readErr   error // Read only after updates has been closed.
}

type publication struct {
	at      time.Time
	gameID  string
	version int
}

type match struct {
	white, black *player
	id, code     string
	version      int
	from, to     string
	sent         time.Time
}

func (b *benchmark) run(ctx context.Context, count, turns int) error {
	players := make([]player, count*2)
	if err := seed(ctx, players); err != nil {
		return err
	}
	matches := make([]match, count)
	for i := range matches {
		matches[i] = match{white: &players[i*2], black: &players[i*2+1]}
	}
	fmt.Printf("games=%d players=%d workers=%d turns=%d\n", count, len(players), b.workers, turns)
	ctx, cancel := context.WithCancel(ctx)
	defer b.http.CloseIdleConnections()
	defer b.readers.Wait()
	defer cancel()

	if err := wave("token+WS", len(players), b.workers, func(i int) error {
		return b.connect(ctx, &players[i])
	}); err != nil {
		return err
	}

	// Take a barrier between phases so every match is active before the first roll.
	heartbeat := make(chan error, 1)
	stop := make(chan struct{})
	go func() { heartbeat <- b.keepOnline(ctx, players, stop) }()
	steps := []string{"create_room", "join_room", "ready_host", "ready_guest", "start_snapshot"}
	// With the first legal pawn move, opposing pieces cannot capture before ply seven.
	for range turns {
		steps = append(steps, "roll", "legal_snapshot", "move")
	}
	turn := 0
	for _, step := range append(steps, "resign") {
		if step == "roll" {
			turn++
		}
		label := step
		if turns > 1 && turn > 0 && step != "resign" {
			label = fmt.Sprintf("%d.%s", turn, step)
		}
		err := wave(label, count, b.workers, func(i int) error {
			return b.step(ctx, &matches[i], step, turn)
		})
		if err == nil && (step == "roll" || step == "move" || step == "resign") {
			err = verifyDelivery(ctx, matches, label)
		}
		if err != nil {
			cancel()
			<-heartbeat
			return err
		}
	}
	close(stop)
	return <-heartbeat
}

func (b *benchmark) keepOnline(ctx context.Context, players []player, stop <-chan struct{}) error {
	ticker := time.NewTicker(8 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stop:
			return nil
		case <-ticker.C:
			if err := wave("heartbeat", len(players), b.workers, func(i int) error {
				return b.request(ctx, &players[i], "presence", map[string]bool{"online": true}, nil)
			}); err != nil {
				return err
			}
		}
	}
}

func (b *benchmark) step(ctx context.Context, m *match, step string, turn int) error {
	if step == "start_snapshot" || step == "legal_snapshot" {
		return b.snapshot(ctx, m, turn)
	}

	actor := m.white
	action := map[string]any{"id": rand.Text(), "type": step}
	switch step {
	case "create_room":
	case "join_room":
		actor = m.black
		action["code"] = m.code
	case "ready_host", "ready_guest":
		if step == "ready_guest" {
			actor = m.black
		}
		action["type"] = "ready"
		action["game_id"] = m.id
	default:
		if turn%2 == 0 {
			actor = m.black
		}
		action["game_id"] = m.id
		action["version"] = m.version
		if step == "move" {
			action["from"], action["to"] = m.from, m.to
		}
	}
	var receipt struct {
		GameID  string `json:"game_id"`
		Version int
		Code    string
	}
	m.sent = time.Now()
	if err := b.request(ctx, actor, "actions", action, &receipt); err != nil {
		return err
	}
	if step == "create_room" {
		if len(receipt.Code) != 8 || receipt.GameID == "" {
			return errors.New("invalid room receipt")
		}
		m.id, m.code = receipt.GameID, receipt.Code
	}
	if receipt.GameID != m.id || receipt.Version != m.version+1 {
		return fmt.Errorf("unexpected receipt for %s version %d: %+v", m.id, m.version, receipt)
	}
	m.version = receipt.Version
	return nil
}

func (b *benchmark) snapshot(ctx context.Context, m *match, turn int) error {
	var view struct {
		ID, Status   string
		Version      int
		White, Black struct{ ID string }
		State        struct{ Turn string }
		Legal        []struct{ From, To string }
	}
	actor, expected := m.white, "white"
	if turn > 0 && turn%2 == 0 {
		actor, expected = m.black, "black"
	}
	if err := b.request(ctx, actor, "games/"+m.id, nil, &view); err != nil {
		return err
	}
	if view.ID != m.id || view.Version != m.version || view.Status != "active" || view.State.Turn != expected {
		return fmt.Errorf("expected %s v%d %s to move, got %s v%d %s %s", m.id, m.version, expected, view.ID, view.Version, view.Status, view.State.Turn)
	}
	if view.White.ID == m.black.id && turn == 0 {
		m.white, m.black = m.black, m.white
	}
	if view.White.ID != m.white.id || view.Black.ID != m.black.id {
		return errors.New("unexpected players")
	}
	if turn > 0 {
		if len(view.Legal) == 0 {
			return errors.New("no opening moves")
		}
		m.from, m.to = view.Legal[0].From, view.Legal[0].To
	}
	return nil
}

func (b *benchmark) request(ctx context.Context, p *player, path string, input, output any) error {
	method := http.MethodGet
	var data []byte
	if input != nil {
		var err error
		data, err = json.Marshal(input)
		if err != nil {
			return err
		}
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, b.api+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s HTTP %d: %.200s", path, resp.StatusCode, body)
	}
	if output == nil {
		return nil
	}
	return json.Unmarshal(body, output)
}

func (b *benchmark) connect(ctx context.Context, p *player) error {
	var auth struct{ Token string }
	if err := b.request(ctx, p, "realtime/token", struct{}{}, &auth); err != nil {
		return err
	}

	handshake, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(handshake, b.ws, &websocket.DialOptions{HTTPClient: b.http})
	if err != nil {
		return err
	}
	conn.SetReadLimit(1 << 20)
	command, _ := json.Marshal(map[string]any{"id": 1, "connect": map[string]string{"token": auth.Token}})
	if err := conn.Write(handshake, websocket.MessageText, command); err != nil {
		conn.CloseNow()
		return err
	}
	_, frame, err := conn.Read(handshake)
	if err != nil {
		conn.CloseNow()
		return err
	}
	var reply struct {
		Connect struct{ Subs map[string]json.RawMessage }
	}
	err = json.Unmarshal(frame, &reply)
	if _, ok := reply.Connect.Subs["user:"+p.id]; err != nil || !ok || len(reply.Connect.Subs) != 1 {
		conn.CloseNow()
		return fmt.Errorf("expected one personal subscription: %.200s", frame)
	}
	p.updates = make(chan publication, 32)
	b.readers.Go(func() { p.listen(ctx, conn) })
	return nil
}

type notification struct {
	Push struct {
		Channel string
		Pub     struct {
			Data struct {
				Type string
				Game struct {
					ID      string
					Version int
				}
			}
		}
	}
}

func (p *player) listen(ctx context.Context, conn *websocket.Conn) {
	defer close(p.updates)
	defer conn.CloseNow()
	for {
		_, frame, err := conn.Read(ctx)
		if err != nil {
			p.readErr = err
			return
		}
		for line := range bytes.SplitSeq(frame, []byte{'\n'}) {
			if len(line) > 0 {
				if err := p.consume(ctx, conn, line); err != nil {
					p.readErr = err
					return
				}
			}
		}
	}
}

func (p *player) consume(ctx context.Context, conn *websocket.Conn, line []byte) error {
	if bytes.Equal(line, []byte("{}")) {
		return conn.Write(ctx, websocket.MessageText, line)
	}
	var reply notification
	if json.Unmarshal(line, &reply) != nil || reply.Push.Channel != "user:"+p.id {
		return fmt.Errorf("unexpected publication: %.150s", line)
	}
	event := reply.Push.Pub.Data
	if event.Type != "game" {
		return nil
	}
	select {
	case p.updates <- publication{time.Now(), event.Game.ID, event.Game.Version}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *player) waitFor(ctx context.Context, m match) (time.Duration, error) {
	for {
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("%s version %d for %s: %w", m.id, m.version, p.id, ctx.Err())
		case update, ok := <-p.updates:
			if !ok {
				return 0, fmt.Errorf("closed WS for %s: %w", p.id, p.readErr)
			}
			if update.gameID != m.id || update.version > m.version {
				return 0, fmt.Errorf("wrong game or version for %s", p.id)
			}
			if update.version == m.version {
				return update.at.Sub(m.sent), nil
			}
		}
	}
}

// Measure from the start of each HTTP action until both players saw that exact version.
func verifyDelivery(ctx context.Context, matches []match, step string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return measure(step+"→both WS", len(matches), len(matches), func(i int) (time.Duration, error) {
		m := matches[i]
		white, err := m.white.waitFor(ctx, m)
		if err != nil {
			return 0, err
		}
		black, err := m.black.waitFor(ctx, m)
		return max(white, black), err
	})
}

func wave(name string, count, workers int, f func(int) error) error {
	return measure(name, count, workers, func(i int) (time.Duration, error) {
		start := time.Now()
		err := f(i)
		return time.Since(start), err
	})
}

func measure(name string, count, workers int, f func(int) (time.Duration, error)) error {
	var next atomic.Int64
	var wg sync.WaitGroup
	times := make([]time.Duration, count)
	errs := make([]error, count)
	start := time.Now()
	for range min(count, workers) {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= count {
					return
				}
				times[i], errs[i] = f(i)
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	var firstErr error
	ok := times[:0]
	for i, err := range errs {
		if err == nil {
			ok = append(ok, times[i])
		} else if firstErr == nil {
			firstErr = fmt.Errorf("%s #%d: %w", name, i, err)
		}
	}
	slices.Sort(ok)
	percentile := func(n int) time.Duration {
		if len(ok) == 0 {
			return 0
		}
		return ok[(n*len(ok)+99)/100-1].Round(time.Microsecond)
	}
	fmt.Printf("%-17s ok=%d errors=%d p50=%s p95=%s p99=%s phase=%s\n", name, len(ok), count-len(ok), percentile(50), percentile(95), percentile(99), elapsed.Round(time.Millisecond))
	return firstErr
}

// Seed in one atomic SQL statement. Real session validation is used on every HTTP request.
func seed(ctx context.Context, players []player) error {
	config, err := pgx.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil || !strings.HasSuffix(config.Database, "_load") || (config.Host != "127.0.0.1" && config.Host != "::1") {
		return errors.New("DATABASE_URL must use loopback IP and a database ending in _load")
	}
	for _, fallback := range config.Fallbacks {
		if fallback.Host != config.Host {
			return errors.New("unexpected database fallback")
		}
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	var database string
	if err := conn.QueryRow(ctx, "select current_database()").Scan(&database); err != nil {
		return err
	}
	if database != config.Database {
		return errors.New("unexpected load test database")
	}

	names := make([]string, len(players))
	hashes := make([][]byte, len(players))
	for i := range players {
		var entropy [32]byte
		rand.Read(entropy[:])
		players[i].token = base64.RawURLEncoding.EncodeToString(entropy[:])
		hash := sha256.Sum256([]byte(players[i].token))
		hashes[i] = hash[:]
		names[i] = "load" + strings.ToLower(rand.Text()[:16])
	}
	rows, err := conn.Query(ctx, `
  WITH fixtures AS (
    SELECT * FROM unnest($1::text[],$2::bytea[]) WITH ORDINALITY AS f(name,hash,num)
  ), accounts AS (
    INSERT INTO players(name,email) SELECT name,name || '@example.invalid' FROM fixtures
    RETURNING id,name
  ), issued AS (
    INSERT INTO sessions(player_id,token_hash,expires_at)
    SELECT id,hash,now()+interval '1 hour' FROM accounts JOIN fixtures USING(name)
    RETURNING player_id,token_hash
  )
  SELECT player_id FROM issued JOIN fixtures ON token_hash=hash ORDER BY num`, names, hashes)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(ids) != len(players) {
		return errors.New("incomplete seed")
	}
	for i := range players {
		players[i].id = ids[i]
	}
	return nil
}
