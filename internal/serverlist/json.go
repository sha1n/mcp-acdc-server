package serverlist

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// The JSON spelling of a result: an unknown scalar is null, never a zero
// value, and an unselected section is absent.
type (
	jsonDocument struct {
		Servers     []jsonServer      `json:"servers,omitzero"`
		Clients     []jsonClient      `json:"clients,omitzero"`
		Settings    []jsonSettings    `json:"settings,omitzero"`
		Unavailable []jsonUnavailable `json:"unavailable"`
	}

	jsonServer struct {
		ServerID    string     `json:"server_id"`
		PID         *int       `json:"pid"`
		State       string     `json:"state"`
		Version     *string    `json:"version"`
		StartedAt   *time.Time `json:"started_at"`
		ClientCount *int       `json:"client_count"`
		ViewersLive *bool      `json:"viewers_live"`
		UIURL       *string    `json:"ui_url"`
		LogPath     *string    `json:"log_path"`
		ContentDir  *string    `json:"content_dir"`
	}

	jsonClient struct {
		ServerID    string     `json:"server_id"`
		ServerPID   *int       `json:"server_pid"`
		SessionID   string     `json:"session_id"`
		ProxyPID    *int       `json:"proxy_pid"`
		HostName    *string    `json:"host_name"`
		HostVersion *string    `json:"host_version"`
		AttachedAt  *time.Time `json:"attached_at"`
	}

	jsonSettings struct {
		ServerID string         `json:"server_id"`
		PID      *int           `json:"pid"`
		Values   map[string]any `json:"values"`
	}

	jsonUnavailable struct {
		ServerID string `json:"server_id"`
		PID      *int   `json:"pid"`
		Section  string `json:"section"`
		Reason   string `json:"reason"`
	}
)

// RenderJSON writes r as one JSON document indented by two spaces and ended
// by a newline. Its keys are the selected sections in the order servers,
// clients, settings, then unavailable, which is always present; a selected
// empty section is an empty array. An unknown value is null, identities are
// whole and times are UTC RFC 3339.
func RenderJSON(w io.Writer, r Result) error {
	doc := jsonDocument{Unavailable: make([]jsonUnavailable, 0, len(r.Unavailable))}
	if r.Selection.Servers {
		doc.Servers = make([]jsonServer, 0, len(r.Servers))
	}
	for _, s := range r.Servers {
		doc.Servers = append(doc.Servers, jsonServer{
			ServerID:    s.ID,
			PID:         known(s.PID),
			State:       s.State,
			Version:     known(s.Version),
			StartedAt:   s.StartedAt,
			ClientCount: s.ClientCount,
			ViewersLive: s.ViewersLive,
			UIURL:       known(s.UIURL),
			LogPath:     known(s.LogPath),
			ContentDir:  known(s.ContentDir),
		})
	}
	if r.Selection.Clients {
		doc.Clients = make([]jsonClient, 0, len(r.Clients))
	}
	for _, c := range r.Clients {
		doc.Clients = append(doc.Clients, jsonClient{
			ServerID:    c.ServerID,
			ServerPID:   known(c.ServerPID),
			SessionID:   c.SessionID,
			ProxyPID:    known(c.ProxyPID),
			HostName:    known(c.HostName),
			HostVersion: known(c.HostVersion),
			AttachedAt:  c.AttachedAt,
		})
	}
	if r.Selection.Settings {
		doc.Settings = make([]jsonSettings, 0, len(r.Settings))
	}
	for _, s := range r.Settings {
		values := s.Values
		if values == nil {
			values = map[string]any{}
		}
		doc.Settings = append(doc.Settings, jsonSettings{ServerID: s.ServerID, PID: known(s.PID), Values: values})
	}
	for _, u := range r.Unavailable {
		doc.Unavailable = append(doc.Unavailable, jsonUnavailable{ServerID: u.ServerID, PID: known(u.PID), Section: u.Section, Reason: u.Reason})
	}

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetIndent("", "  ")
	// Paths and URLs are read by people and scripts, not embedded in HTML.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("failed to encode the list: %w", err)
	}
	if _, err := w.Write(out.Bytes()); err != nil {
		return fmt.Errorf("failed to write the list: %w", err)
	}
	return nil
}

// known returns nil for a zero value, which is how the model spells unknown.
func known[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}
