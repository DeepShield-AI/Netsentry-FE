// ManifestStore is the interface that both JSON-backed Manifest and
// SQLiteManifest implement. This allows the agent to use either backend
// transparently.
package manifest

// ManifestStore defines the operations for a segment manifest backend.
type ManifestStore interface {
	Register(fullPath string) (bool, error)
	SegmentsInRange(sinceNs, untilNs int64) []*Segment
	All() []*Segment
	Count() int
	Remove(name string)
	Save() error
}
