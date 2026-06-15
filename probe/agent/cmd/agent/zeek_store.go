package main

import "context"

// ZeekQuerier abstracts the Zeek data query interface used by HTTP handlers.
type ZeekQuerier interface {
	QueryZeekConn(ctx context.Context, limit int) (any, error)
	QueryZeekDNS(ctx context.Context, limit int) (any, error)
	QueryZeekHTTP(ctx context.Context, limit int) (any, error)
	QueryZeekSSL(ctx context.Context, limit int) (any, error)
	QueryZeekFiles(ctx context.Context, limit int) (any, error)
	QueryZeekStats(ctx context.Context) (any, error)
}

// zeekStore is the package-level Zeek query backend, set during init.
// When ClickHouse is unavailable or Zeek is disabled, this is a noop.
var zeekStore ZeekQuerier = &noopZeekStore{}

// noopZeekStore returns empty results when Zeek is not configured.
type noopZeekStore struct{}

func (n *noopZeekStore) QueryZeekConn(_ context.Context, _ int) (any, error) {
	return []struct{}{}, nil
}
func (n *noopZeekStore) QueryZeekDNS(_ context.Context, _ int) (any, error) {
	return []struct{}{}, nil
}
func (n *noopZeekStore) QueryZeekHTTP(_ context.Context, _ int) (any, error) {
	return []struct{}{}, nil
}
func (n *noopZeekStore) QueryZeekSSL(_ context.Context, _ int) (any, error) {
	return []struct{}{}, nil
}
func (n *noopZeekStore) QueryZeekFiles(_ context.Context, _ int) (any, error) {
	return []struct{}{}, nil
}
func (n *noopZeekStore) QueryZeekStats(_ context.Context) (any, error) {
	return map[string]int{
		"conn_count":         0,
		"dns_count":          0,
		"http_count":         0,
		"ssl_count":          0,
		"files_count":        0,
		"segments_processed": 0,
	}, nil
}
