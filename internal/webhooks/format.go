package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	userAgent       = "OpenTTD-Server-Manager"
	headerEvent     = "X-OpenTTD-Event"
	headerSignature = "X-OpenTTD-Signature-256"
)

// Size limits of chat messages, within those of Discord embeds.
const (
	maxTitleBytes      = 256
	maxTextBytes       = 2000
	maxFieldValueBytes = 1024
)

// Colors of the Discord and Slack formats.
const (
	colorGreen  = 0x2ecc71
	colorRed    = 0xe74c3c
	colorAmber  = 0xf39c12
	colorBlue   = 0x3498db
	colorPurple = 0x9b59b6
)

// Payload is the content of one delivery. It is the body of the generic format.
type Payload struct {
	Event      string    `json:"event"`
	ServerID   string    `json:"serverId"`
	ServerName string    `json:"serverName"`
	Actor      string    `json:"actor"`
	Summary    string    `json:"summary"`
	Timestamp  time.Time `json:"timestamp"`
}

type discordMessage struct {
	Embeds []discordEmbed `json:"embeds"`
}

type discordEmbed struct {
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Color       int            `json:"color"`
	Fields      []discordField `json:"fields"`
	Timestamp   string         `json:"timestamp"`
}

type discordField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

type slackMessage struct {
	Text        string            `json:"text"`
	Attachments []slackAttachment `json:"attachments"`
}

type slackAttachment struct {
	Color  string       `json:"color"`
	Title  string       `json:"title"`
	Text   string       `json:"text"`
	Fields []slackField `json:"fields"`
}

type slackField struct {
	Title string `json:"title"`
	Value string `json:"value"`
	Short bool   `json:"short"`
}

// encode renders p in the format of r and returns the request body and headers.
func encode(r record, p Payload) ([]byte, http.Header, error) {
	var message any
	switch r.Format {
	case FormatGeneric:
		message = p
	case FormatDiscord:
		message = discordPayload(p)
	case FormatSlack:
		message = slackPayload(p)
	default:
		return nil, nil, fmt.Errorf("unknown webhook format %q", r.Format)
	}
	body, err := json.Marshal(message)
	if err != nil {
		return nil, nil, fmt.Errorf("encode %s payload: %w", r.Format, err)
	}
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("User-Agent", userAgent)
	if r.Format == FormatGeneric {
		header.Set(headerEvent, p.Event)
		if r.secret != "" {
			header.Set(headerSignature, sign(r.secret, body))
		}
	}
	return body, header, nil
}

// sign returns the signature header value of body.
func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body) // never fails
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type fact struct{ name, value string }

// facts lists the non-empty details shown next to the summary.
func facts(p Payload) []fact {
	server := p.ServerName
	if server == "" {
		server = p.ServerID
	}
	all := []fact{{"Server", server}, {"Actor", p.Actor}, {"Event", p.Event}}
	out := all[:0]
	for _, f := range all {
		if f.value != "" {
			out = append(out, f)
		}
	}
	return out
}

// title turns an action such as "player.joined" into "Player joined".
func title(action string) string {
	s := strings.NewReplacer(".", " ", "_", " ").Replace(action)
	if s == "" {
		return "Event"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// color picks a color from the last part of an action.
func color(action string) int {
	switch action[strings.LastIndexByte(action, '.')+1:] {
	case "started", "joined", "created", "founded":
		return colorGreen
	case "crashed", "banned", "deleted":
		return colorRed
	case "kicked", "stopped", "reset":
		return colorAmber
	case "restarted", "updated", "uploaded", "loaded", "test":
		return colorBlue
	default:
		return colorPurple
	}
}

// Player and server names are chosen by strangers, so the markup of the chat
// services is escaped: no injected links in Discord, no mentions in Slack.
var (
	discordEscaper = strings.NewReplacer(
		`\`, `\\`, `*`, `\*`, `_`, `\_`, "`", "\\`", `~`, `\~`, `|`, `\|`,
		`[`, `\[`, `]`, `\]`, `<`, `\<`, `>`, `\>`)
	slackEscaper = strings.NewReplacer(`&`, "&amp;", `<`, "&lt;", `>`, "&gt;")
)

func discordPayload(p Payload) discordMessage {
	embed := discordEmbed{
		Title:       truncate(title(p.Event), maxTitleBytes),
		Description: truncate(discordEscaper.Replace(p.Summary), maxTextBytes),
		Color:       color(p.Event),
		Fields:      []discordField{},
		Timestamp:   p.Timestamp.UTC().Format(time.RFC3339),
	}
	for _, f := range facts(p) {
		embed.Fields = append(embed.Fields, discordField{
			Name: f.name, Value: truncate(discordEscaper.Replace(f.value), maxFieldValueBytes), Inline: true,
		})
	}
	return discordMessage{Embeds: []discordEmbed{embed}}
}

func slackPayload(p Payload) slackMessage {
	summary := truncate(slackEscaper.Replace(p.Summary), maxTextBytes)
	attachment := slackAttachment{
		Color:  fmt.Sprintf("#%06x", color(p.Event)),
		Title:  truncate(slackEscaper.Replace(title(p.Event)), maxTitleBytes),
		Text:   summary,
		Fields: []slackField{},
	}
	for _, f := range facts(p) {
		attachment.Fields = append(attachment.Fields, slackField{
			Title: f.name, Value: truncate(slackEscaper.Replace(f.value), maxFieldValueBytes), Short: true,
		})
	}
	return slackMessage{Text: summary, Attachments: []slackAttachment{attachment}}
}
