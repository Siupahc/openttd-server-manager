package admin

import (
	"fmt"
	"time"
)

// Event is something the server told us, or the end of the session. Use a type
// switch on the concrete (non-pointer) types below.
type Event interface{ adminEvent() }

// WelcomeInfo describes the server and its current map (SERVER_WELCOME).
type WelcomeInfo struct {
	ServerName string
	Version    string
	Dedicated  bool
	// MapName is always empty with OpenTTD 15.3; the field is a leftover of
	// the protocol.
	MapName   string
	Seed      uint32
	Landscape Landscape
	// StartDate is an OpenTTD calendar date, see DateToTime.
	StartDate uint32
	MapWidth  uint16
	MapHeight uint16
}

// WelcomeEvent is sent after connecting and again after every new or loaded
// game.
type WelcomeEvent struct {
	WelcomeInfo
}

// DateEvent carries the current calendar date of the game.
type DateEvent struct {
	Date uint32
}

// Time returns the date as midnight UTC.
func (e DateEvent) Time() time.Time { return DateToTime(e.Date) }

// String returns the date as YYYY-MM-DD.
func (e DateEvent) String() string { return FormatDate(e.Date) }

// ClientJoinEvent announces a new client. It follows its ClientInfoEvent.
type ClientJoinEvent struct {
	ClientID uint32
}

// ClientInfoEvent describes a client.
type ClientInfoEvent struct {
	ClientID uint32
	// Hostname is the network address of the client; empty for the server.
	Hostname string
	Name     string
	// Language is always 0 with OpenTTD 15.3.
	Language  uint8
	JoinDate  uint32
	CompanyID uint8
}

// ClientUpdateEvent reports a renamed client or a change of company.
type ClientUpdateEvent struct {
	ClientID  uint32
	Name      string
	CompanyID uint8
}

// ClientQuitEvent reports that a client left.
type ClientQuitEvent struct {
	ClientID uint32
}

// ClientErrorEvent reports that a client was dropped because of an error.
type ClientErrorEvent struct {
	ClientID  uint32
	ErrorCode NetworkErrorCode
}

// CompanyNewEvent announces a new company. Company IDs are zero based.
type CompanyNewEvent struct {
	CompanyID uint8
}

// CompanyInfoEvent describes a company.
type CompanyInfoEvent struct {
	CompanyID   uint8
	Name        string
	ManagerName string
	Colour      uint8
	// Protected is always true with vanilla OpenTTD 15.3, which removed company
	// passwords but still sends the field. JGRPP reports true only for a
	// company that is password protected.
	Protected            bool
	InauguratedYear      uint32
	IsAI                 bool
	QuartersOfBankruptcy uint8
}

// CompanyUpdateEvent reports changed company details.
type CompanyUpdateEvent struct {
	CompanyID            uint8
	Name                 string
	ManagerName          string
	Colour               uint8
	Protected            bool
	QuartersOfBankruptcy uint8
}

// CompanyRemoveEvent reports a removed company. The server sends it to every
// admin, subscribed or not.
type CompanyRemoveEvent struct {
	CompanyID uint8
	Reason    CompanyRemoveReason
}

// EconomyQuarter is the economic result of one finished quarter.
type EconomyQuarter struct {
	CompanyValue int64 `json:"companyValue"`
	// Performance is the company score, from 0 to 1000.
	Performance uint16 `json:"performance"`
	// DeliveredCargo saturates at 65535.
	DeliveredCargo uint16 `json:"deliveredCargo"`
}

// CompanyEconomyEvent carries the finances of a company
// (SERVER_COMPANY_ECONOMY). Amounts are in OpenTTD's base currency (pounds),
// whatever currency the players have chosen to display.
type CompanyEconomyEvent struct {
	CompanyID uint8 `json:"companyId"`
	// Money is the cash of the company and may be negative.
	Money int64 `json:"money"`
	Loan  int64 `json:"loan"`
	// Income is the balance of all income and expenses of the current year,
	// negative when the company has spent more than it earned.
	Income int64 `json:"income"`
	// DeliveredCargo counts the current quarter and saturates at 65535.
	DeliveredCargo uint16 `json:"deliveredCargo"`
	// History holds the last quarter at index 0 and the one before at index 1.
	// Quarters from before the company existed are zero.
	History [2]EconomyQuarter `json:"history"`
}

// VehicleCounts is a number per kind of transport.
type VehicleCounts struct {
	Trains uint16 `json:"trains"`
	Trucks uint16 `json:"trucks"` // OpenTTD lorries
	Buses  uint16 `json:"buses"`
	Planes uint16 `json:"planes"`
	Ships  uint16 `json:"ships"`
}

// Total returns the sum over all kinds. A station with several facilities is
// counted once for each of them.
func (v VehicleCounts) Total() int {
	return int(v.Trains) + int(v.Trucks) + int(v.Buses) + int(v.Planes) + int(v.Ships)
}

// CompanyStatsEvent carries the vehicle and station counts of a company
// (SERVER_COMPANY_STATS).
type CompanyStatsEvent struct {
	CompanyID uint8         `json:"companyId"`
	Vehicles  VehicleCounts `json:"vehicles"`
	// Stations counts rail stations, lorry stops, bus stops, airports and docks.
	Stations VehicleCounts `json:"stations"`
}

// ConsoleEvent is a line printed on the server console. Origin is "console"
// or the category of a debug message such as "net". Messages may start with
// invisible Unicode direction marks such as U+200E.
type ConsoleEvent struct {
	Origin  string
	Message string
}

// ChatEvent is a chat message or chat-like notice. Messages sent by an admin
// are not echoed back to admins.
type ChatEvent struct {
	Action   NetworkAction
	DestType DestType
	// ClientID is the sender.
	ClientID uint32
	Message  string
	// Data depends on the action, e.g. the amount for ActionGiveMoney.
	Data uint64
}

// CommandEvent reports a command a client gave, such as building a piece of
// track. The server passes commands on before it executes them, so a few may
// still fail. Those of the server itself, which include the AIs and the game
// script, are not reported: they would drown everything else.
type CommandEvent struct {
	ClientID  uint32
	CompanyID uint8
	// Name is OpenTTD's name of the command, such as "CmdBuildRailroadTrack".
	// The names and their IDs differ between releases; it is empty for a command
	// the server did not name.
	Name string
}

// NewGameEvent announces that the server starts a new or loaded game. A
// WelcomeEvent follows.
type NewGameEvent struct{}

// ShutdownEvent announces that the server is shutting down.
type ShutdownEvent struct{}

// ErrorEvent reports a SERVER_ERROR packet. The session ends right after it.
type ErrorEvent struct {
	Code NetworkErrorCode
}

// DisconnectEvent is the last event of a session; the event channel is closed
// after it. Err wraps ErrClosed after Client.Close or a lost connection, and
// ErrProtocol or a *ServerError when the session ended for those reasons.
type DisconnectEvent struct {
	Err error
}

func (WelcomeEvent) adminEvent()        {}
func (DateEvent) adminEvent()           {}
func (ClientJoinEvent) adminEvent()     {}
func (ClientInfoEvent) adminEvent()     {}
func (ClientUpdateEvent) adminEvent()   {}
func (ClientQuitEvent) adminEvent()     {}
func (ClientErrorEvent) adminEvent()    {}
func (CompanyNewEvent) adminEvent()     {}
func (CompanyInfoEvent) adminEvent()    {}
func (CompanyUpdateEvent) adminEvent()  {}
func (CompanyRemoveEvent) adminEvent()  {}
func (CompanyEconomyEvent) adminEvent() {}
func (CompanyStatsEvent) adminEvent()   {}
func (ConsoleEvent) adminEvent()        {}
func (ChatEvent) adminEvent()           {}
func (CommandEvent) adminEvent()        {}
func (NewGameEvent) adminEvent()        {}
func (ShutdownEvent) adminEvent()       {}
func (ErrorEvent) adminEvent()          {}
func (DisconnectEvent) adminEvent()     {}

// DateToTime converts an OpenTTD calendar date, the number of days since
// 1 January of year 0 in the proleptic Gregorian calendar, to midnight UTC.
func DateToTime(date uint32) time.Time {
	return time.Date(0, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(date))
}

// FormatDate formats an OpenTTD calendar date as YYYY-MM-DD. Years beyond
// 9999, which OpenTTD allows, use more digits.
func FormatDate(date uint32) string {
	year, month, day := DateToTime(date).Date()
	return fmt.Sprintf("%04d-%02d-%02d", year, int(month), day)
}

// FormatEconDate formats an economy date as YYYY-MM-DD. In wallclock mode
// (economy.timekeeping_units = 1) OpenTTD and JGRPP count economy dates in
// years of 360 days and months of 30 days, unlike the calendar dates that
// FormatDate handles; ClientInfoEvent.JoinDate is one of them.
func FormatEconDate(date uint32) string {
	year := date / 360
	rest := date % 360
	return fmt.Sprintf("%04d-%02d-%02d", year, rest/30+1, rest%30+1)
}
