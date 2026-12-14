package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"flag"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"time"

	_ "github.com/mattn/go-sqlite3"
	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	status "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/proto"
	"vibes-network-visualizer/internal/otelconn"
)

const maxBatch = 8 << 20

func openStore(path string) (*sql.DB, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS otlp_batches (
		signal TEXT NOT NULL CHECK (signal IN ('metrics', 'traces', 'logs')),
		digest BLOB NOT NULL,
		received_at TEXT NOT NULL,
		payload BLOB NOT NULL,
		PRIMARY KEY (signal, digest)
	)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func receiver(db *sql.DB, token string, conn *otelconn.Connector) http.Handler {
	tokenHash := sha256.Sum256([]byte("Bearer " + token))
	mux := http.NewServeMux()
	for signal, factory := range map[string]func() proto.Message{
		"metrics": func() proto.Message { return new(metrics.ExportMetricsServiceRequest) },
		"traces":  func() proto.Message { return new(traces.ExportTraceServiceRequest) },
		"logs":    func() proto.Message { return new(logs.ExportLogsServiceRequest) },
	} {
		mux.HandleFunc("POST /v1/"+signal, func(w http.ResponseWriter, r *http.Request) {
			provided := sha256.Sum256([]byte(r.Header.Get("Authorization")))
			if subtle.ConstantTimeCompare(provided[:], tokenHash[:]) != 1 {
				fail(w, http.StatusUnauthorized, 16, "authentication required")
				return
			}
			contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if contentType != "application/x-protobuf" {
				fail(w, http.StatusUnsupportedMediaType, 3, "use binary OTLP protobuf")
				return
			}
			encoded, err := io.ReadAll(io.LimitReader(r.Body, maxBatch+1))
			if err != nil {
				fail(w, http.StatusBadRequest, 3, "cannot read batch")
				return
			}
			if len(encoded) > maxBatch {
				fail(w, http.StatusRequestEntityTooLarge, 8, "batch exceeds limit")
				return
			}
			payload := encoded
			switch r.Header.Get("Content-Encoding") {
			case "", "identity":
			case "gzip":
				reader, err := gzip.NewReader(bytes.NewReader(encoded))
				if err != nil {
					fail(w, http.StatusBadRequest, 3, "invalid gzip batch")
					return
				}
				defer reader.Close()
				payload, err = io.ReadAll(io.LimitReader(reader, maxBatch+1))
				if err != nil {
					fail(w, http.StatusBadRequest, 3, "invalid gzip batch")
					return
				}
				if len(payload) > maxBatch {
					fail(w, http.StatusRequestEntityTooLarge, 8, "decoded batch exceeds limit")
					return
				}
			default:
				fail(w, http.StatusUnsupportedMediaType, 3, "unsupported content encoding")
				return
			}
			decoded := factory()
			if err := proto.Unmarshal(payload, decoded); err != nil {
				fail(w, http.StatusBadRequest, 3, "invalid OTLP batch")
				return
			}
			digest := sha256.Sum256(payload)
			_, err = db.ExecContext(r.Context(), `INSERT INTO otlp_batches
				(signal, digest, received_at, payload) VALUES (?, ?, ?, ?)
				ON CONFLICT(signal, digest) DO NOTHING`, signal, digest[:], time.Now().UTC().Format(time.RFC3339Nano), payload)
			if err != nil {
				log.Printf("store %s batch: %v", signal, err)
				fail(w, http.StatusServiceUnavailable, 14, "telemetry store unavailable")
				return
			}
			if conn != nil {
				if err := conn.Publish(r.Context(), otelconn.Signal(signal), digest[:], decoded); err != nil {
					log.Printf("otel connector %s: %s", signal, err.Error())
				}
			}
			// Each successful OTLP export response is an empty protobuf message.
			w.Header().Set("Content-Type", "application/x-protobuf")
			w.WriteHeader(http.StatusOK)
		})
	}
	return mux
}

func fail(w http.ResponseWriter, httpCode int, code int32, message string) {
	body, _ := proto.Marshal(&status.Status{Code: code, Message: message})
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(httpCode)
	_, _ = w.Write(body)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:14318", "loopback address for the local Collector exporter")
	path := flag.String("db", "vibes-telemetry.db", "SQLite telemetry database path")
	cloudOutput := flag.String("cloud-tests-out", "", "optional normalized cloud test snapshot JSON path")
	cloudTargets := flag.String("cloud-targets", "", "optional JSON map of test ID to configured target")
	flag.Parse()
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		log.Fatal("addr must be a loopback IP and port")
	}
	token := os.Getenv("VIBES_OTLP_TOKEN")
	if token == "" {
		log.Fatal("set VIBES_OTLP_TOKEN for the Collector exporter")
	}
	db, err := openStore(*path)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	conn := otelconn.New()
	if err := otelconn.Attach(conn); err != nil {
		log.Fatal(err)
	}
	if *cloudOutput != "" {
		targets, err := configuredCloudTargets(*cloudTargets)
		if err != nil {
			log.Fatal(err)
		}
		snapshot := &cloudSnapshot{path: *cloudOutput, targets: targets}
		if _, err := conn.Use("cloud-tests", snapshot.consume); err != nil {
			log.Fatal(err)
		}
	}
	server := &http.Server{
		Addr: *addr, Handler: receiver(db, token, conn),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second,
	}
	log.Printf("OTLP ingestion listening on %s", *addr)
	log.Fatal(server.ListenAndServe())
}
