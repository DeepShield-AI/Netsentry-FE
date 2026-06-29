package uplink

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	driver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// PullQuery is the JSON body for POST /api/query (received from the server).
type PullQuery struct {
	Table     string            `json:"table"`
	TimeRange PullTimeRange     `json:"time_range"`
	Filters   map[string]string `json:"filters,omitempty"`
	Limit     int               `json:"limit,omitempty"`
	Columns   []string          `json:"columns,omitempty"`
	OrderBy   string            `json:"order_by,omitempty"`
	OrderDesc bool              `json:"order_desc,omitempty"`
}

// PullTimeRange specifies the time window for a pull query.
type PullTimeRange struct {
	Start string `json:"start"` // RFC3339 or relative like "-1h"
	End   string `json:"end"`   // RFC3339 or "now"
}

// PullResponse is the response to a pull query.
type PullResponse struct {
	Table   string           `json:"table"`
	Columns []string         `json:"columns"`
	Rows    []map[string]any `json:"rows"`
	Count   int              `json:"count"`
	Error   string           `json:"error,omitempty"`
}

// PullHandler handles incoming pull queries from the server against the
// agent's local ClickHouse database using the native ClickHouse driver.
type PullHandler struct {
	conn         driver.Conn
	database     string
	maxTimeRange time.Duration
	maxRows      int
	apiKey       string // expected key from server
}

// PullConfig configures the pull handler.
type PullConfig struct {
	Conn         driver.Conn
	Database     string
	MaxTimeRange time.Duration
	MaxRows      int
	APIKey       string
}

// NewPullHandler creates a handler for server-initiated pull queries.
func NewPullHandler(cfg PullConfig) *PullHandler {
	if cfg.MaxTimeRange <= 0 {
		cfg.MaxTimeRange = 24 * time.Hour
	}
	if cfg.MaxRows <= 0 {
		cfg.MaxRows = 100000
	}
	return &PullHandler{
		conn:         cfg.Conn,
		database:     cfg.Database,
		maxTimeRange: cfg.MaxTimeRange,
		maxRows:      cfg.MaxRows,
		apiKey:       cfg.APIKey,
	}
}

// ServeHTTP handles POST /api/query.
func (h *PullHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Authenticate
	if h.apiKey != "" {
		key := r.Header.Get("X-Api-Key")
		if key != h.apiKey {
			writeJSONResp(w, http.StatusUnauthorized, PullResponse{Error: "unauthorized"})
			return
		}
	}

	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, PullResponse{Error: "POST required"})
		return
	}

	var q PullQuery
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		writeJSONResp(w, http.StatusBadRequest, PullResponse{Error: "invalid JSON: " + err.Error()})
		return
	}

	resp := h.Execute(q)
	status := http.StatusOK
	if resp.Error != "" {
		status = http.StatusBadRequest
	}
	writeJSONResp(w, status, resp)
}

// Execute runs a pull query against the local database.
func (h *PullHandler) Execute(q PullQuery) PullResponse {
	if h.conn == nil {
		return PullResponse{Error: "local database not available"}
	}

	// Validate table name
	if !isValidPullTable(q.Table) {
		return PullResponse{Error: "invalid table name"}
	}

	// Parse time range
	start, end, err := h.parseTimeRange(q.TimeRange)
	if err != nil {
		return PullResponse{Error: "time_range: " + err.Error()}
	}
	if end.Sub(start) > h.maxTimeRange {
		return PullResponse{Error: fmt.Sprintf("time range exceeds max (%s)", h.maxTimeRange)}
	}

	// Build query
	limit := q.Limit
	if limit <= 0 || limit > h.maxRows {
		limit = h.maxRows
	}

	columns := "*"
	if len(q.Columns) > 0 {
		cols := make([]string, 0, len(q.Columns))
		for _, c := range q.Columns {
			if isValidColumnName(c) {
				cols = append(cols, "`"+c+"`")
			}
		}
		if len(cols) > 0 {
			columns = strings.Join(cols, ", ")
		}
	}

	// Use RFC3339 format for string-typed timestamp columns (lexicographic compare works),
	// and parseDateTimeBestEffort for proper DateTime/DateTime64 columns.
	where := fmt.Sprintf(
		"parseDateTimeBestEffortOrNull(`timestamp`) >= parseDateTimeBestEffort('%s') AND parseDateTimeBestEffortOrNull(`timestamp`) <= parseDateTimeBestEffort('%s')",
		start.Format(time.RFC3339),
		end.Format(time.RFC3339))

	for col, val := range q.Filters {
		if !isValidColumnName(col) {
			continue
		}
		escaped := strings.ReplaceAll(val, "'", "\\'")
		where += fmt.Sprintf(" AND `%s` = '%s'", col, escaped)
	}

	orderBy := "timestamp DESC"
	if q.OrderBy != "" && isValidColumnName(q.OrderBy) {
		dir := "ASC"
		if q.OrderDesc {
			dir = "DESC"
		}
		orderBy = fmt.Sprintf("`%s` %s", q.OrderBy, dir)
	}

	query := fmt.Sprintf("SELECT %s FROM %s.%s WHERE %s ORDER BY %s LIMIT %d",
		columns, h.database, q.Table, where, orderBy, limit)

	slog.Debug("uplink: pull query", "sql", query)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rows, err := h.conn.Query(ctx, query)
	if err != nil {
		return PullResponse{Table: q.Table, Error: "query failed: " + err.Error()}
	}
	defer rows.Close()

	colTypes := rows.ColumnTypes()
	colNames := make([]string, len(colTypes))
	for i, ct := range colTypes {
		colNames[i] = ct.Name()
	}

	var results []map[string]any
	for rows.Next() {
		// Allocate typed scan destinations based on ClickHouse column types.
		values := make([]any, len(colNames))
		for i, ct := range colTypes {
			values[i] = reflectScanDest(ct.DatabaseTypeName())
		}
		if err := rows.Scan(values...); err != nil {
			slog.Warn("uplink: pull scan error", "err", err)
			continue
		}
		row := make(map[string]any, len(colNames))
		for i, col := range colNames {
			row[col] = derefScanDest(values[i])
		}
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		slog.Warn("uplink: pull rows error", "err", err)
	}

	return PullResponse{
		Table:   q.Table,
		Columns: colNames,
		Rows:    results,
		Count:   len(results),
	}
}

func (h *PullHandler) parseTimeRange(tr PullTimeRange) (time.Time, time.Time, error) {
	now := time.Now()

	end := now
	if tr.End != "" && tr.End != "now" {
		t, err := time.Parse(time.RFC3339, tr.End)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("end: %w", err)
		}
		end = t
	}

	var start time.Time
	if strings.HasPrefix(tr.Start, "-") {
		dur, err := time.ParseDuration(tr.Start[1:])
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("start relative: %w", err)
		}
		start = end.Add(-dur)
	} else if tr.Start != "" {
		t, err := time.Parse(time.RFC3339, tr.Start)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("start: %w", err)
		}
		start = t
	} else {
		start = end.Add(-1 * time.Hour)
	}

	return start, end, nil
}

func isValidPullTable(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, ch := range name {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_') {
			return false
		}
	}
	return true
}

func isValidColumnName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, ch := range name {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_') {
			return false
		}
	}
	return true
}

func writeJSONResp(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// reflectScanDest returns a pointer to a typed zero value matching the ClickHouse
// column type. The native clickhouse-go driver requires concrete typed destinations.
func reflectScanDest(dbType string) any {
	dbType = strings.ToLower(dbType)
	switch {
	case strings.Contains(dbType, "string"), strings.Contains(dbType, "fixedstring"),
		strings.Contains(dbType, "enum"), strings.Contains(dbType, "uuid"):
		v := ""
		return &v
	case strings.Contains(dbType, "float64"):
		v := float64(0)
		return &v
	case strings.Contains(dbType, "float32"):
		v := float32(0)
		return &v
	case strings.Contains(dbType, "int64"), strings.Contains(dbType, "uint64"):
		v := uint64(0)
		return &v
	case strings.Contains(dbType, "int32"), strings.Contains(dbType, "uint32"):
		v := uint32(0)
		return &v
	case strings.Contains(dbType, "int16"), strings.Contains(dbType, "uint16"):
		v := uint16(0)
		return &v
	case strings.Contains(dbType, "int8"), strings.Contains(dbType, "uint8"):
		v := uint8(0)
		return &v
	case strings.Contains(dbType, "datetime"), strings.Contains(dbType, "date"):
		v := time.Time{}
		return &v
	case strings.Contains(dbType, "nullable"):
		// For Nullable types, use *any which the driver can handle
		var v any
		return &v
	default:
		var v any
		return &v
	}
}

// derefScanDest dereferences a scan destination pointer to get the value.
func derefScanDest(v any) any {
	switch p := v.(type) {
	case *string:
		return *p
	case *float64:
		return *p
	case *float32:
		return *p
	case *uint64:
		return *p
	case *uint32:
		return *p
	case *uint16:
		return *p
	case *uint8:
		return *p
	case *int64:
		return *p
	case *int32:
		return *p
	case *time.Time:
		return p.Format(time.RFC3339)
	case *any:
		if *p == nil {
			return nil
		}
		if t, ok := (*p).(time.Time); ok {
			return t.Format(time.RFC3339)
		}
		return *p
	default:
		return v
	}
}
