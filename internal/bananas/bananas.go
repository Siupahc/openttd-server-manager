// Package bananas is a client for BaNaNaS, the online content service of
// OpenTTD. The catalog is read over the TCP content protocol of OpenTTD 15.3 and
// files are fetched over HTTPS, the way the game itself does it.
//
// Everything the service sends was written by third parties: treat names,
// descriptions, tags and archives as untrusted.
package bananas

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrNotFound reports content the service does not know.
	ErrNotFound = errors.New("bananas content not found")
	// ErrInvalidInput reports an unknown content type or a malformed content ID.
	ErrInvalidInput = errors.New("invalid bananas request")
	// ErrTooLarge reports a download, catalog or dependency tree over its limit.
	ErrTooLarge = errors.New("bananas content too large")
	// ErrUpstream reports a content service that answered badly or not at all.
	// Failures to reach it at all keep their network error instead.
	ErrUpstream = errors.New("bananas content service error")
)

// ContentType is a kind of content, numbered as OpenTTD 15.3 numbers it on the
// wire.
type ContentType uint8

// The content types of OpenTTD 15.3.
const (
	TypeBaseGraphic       ContentType = 1
	TypeNewGRF            ContentType = 2
	TypeAI                ContentType = 3
	TypeAILibrary         ContentType = 4
	TypeScenario          ContentType = 5
	TypeHeightmap         ContentType = 6
	TypeBaseSound         ContentType = 7
	TypeBaseMusic         ContentType = 8
	TypeGameScript        ContentType = 9
	TypeGameScriptLibrary ContentType = 10
)

var typeNames = map[ContentType]string{
	TypeBaseGraphic:       "basegraphic",
	TypeNewGRF:            "newgrf",
	TypeAI:                "ai",
	TypeAILibrary:         "ailibrary",
	TypeScenario:          "scenario",
	TypeHeightmap:         "heightmap",
	TypeBaseSound:         "basesound",
	TypeBaseMusic:         "basemusic",
	TypeGameScript:        "gamescript",
	TypeGameScriptLibrary: "gamescriptlibrary",
}

// String returns the name used in the API, such as "newgrf".
func (t ContentType) String() string {
	if name, ok := typeNames[t]; ok {
		return name
	}
	return fmt.Sprintf("unknown(%d)", uint8(t))
}

// Valid reports whether t is a content type of OpenTTD.
func (t ContentType) Valid() bool {
	_, ok := typeNames[t]
	return ok
}

// ParseContentType returns the content type with the given name, ignoring case.
// The error wraps ErrInvalidInput.
func ParseContentType(name string) (ContentType, error) {
	for t, n := range typeNames {
		if strings.EqualFold(n, name) {
			return t, nil
		}
	}
	return 0, fmt.Errorf("%w: unknown content type %q", ErrInvalidInput, name)
}

// Entry describes one piece of content in the catalog.
type Entry struct {
	ContentID uint32 `json:"contentId"`
	Type      string `json:"type"`
	// UniqueID is 8 uppercase hex characters. For a NewGRF it is the GRF ID,
	// written as package newgrf writes it.
	UniqueID    string `json:"uniqueId"`
	MD5         string `json:"md5"` // 32 uppercase hex characters
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	URL         string `json:"url,omitempty"` // http or https only
	FileSize    uint32 `json:"fileSize"`      // size of the compressed download
	// Dependencies are the content IDs this content needs. Never nil.
	Dependencies []uint32 `json:"dependencies"`
	Tags         []string `json:"tags"` // never nil
}

// SearchResult is one page of a catalog search.
type SearchResult struct {
	Items     []Entry   `json:"items"` // never nil
	Total     int       `json:"total"` // matches over all pages
	UpdatedAt time.Time `json:"updatedAt"`
}

// DownloadedArchive is a downloaded piece of content.
type DownloadedArchive struct {
	Entry    Entry
	Filename string // a safe filename ending in ".tar"
	TarData  []byte // the decompressed archive, at most MaxDownloadBytes
}
