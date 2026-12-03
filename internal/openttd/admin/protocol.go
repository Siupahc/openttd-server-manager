// Package admin is a native client for the OpenTTD admin network protocol
// (the TCP "admin port"), as spoken by OpenTTD 15.3.
//
// The client authenticates with ADMIN_JOIN_SECURE using the X25519 PAKE
// method, so it only needs the server's admin_password and works with the
// default network.allow_insecure_admin_login = false. Everything after the
// handshake is encrypted.
//
// # Wire format
//
// All integers are little endian, strings are NUL terminated UTF-8.
//
//	plaintext: | size uint16 | type uint8 | payload |
//	encrypted: | size uint16 | mac [16] | encrypted(type uint8 | payload) |
//
// size counts the whole frame including itself and is never encrypted.
//
// # Handshake
//
//	admin  -> server  ADMIN_JOIN_SECURE        name, version, uint16 method mask
//	server -> admin   SERVER_AUTH_REQUEST      uint8 method, server key [32], nonce [24]
//	admin  -> server  ADMIN_AUTH_RESPONSE      client key [32], mac [16], message [8]
//	server -> admin   SERVER_ENABLE_ENCRYPTION nonce [24]
//	                  ---- both directions are encrypted from here on ----
//	server -> admin   SERVER_PROTOCOL
//	server -> admin   SERVER_WELCOME
//
// Sources, all from the OpenTTD 15.3 tag: src/network/core/tcp_admin.h,
// src/network/core/packet.cpp, src/network/network_crypto.cpp,
// src/network/network_admin.cpp and src/3rdparty/monocypher/monocypher.cpp.
package admin

import (
	"math"
	"strconv"
)

// packetType mirrors OpenTTD's PacketAdminType. The values are part of the
// stable admin protocol.
type packetType uint8

// Packets sent by the admin application.
const (
	packetAdminJoin packetType = iota
	packetAdminQuit
	packetAdminUpdateFrequency
	packetAdminPoll
	packetAdminChat
	packetAdminRcon
	packetAdminGameScript
	packetAdminPing
	packetAdminExternalChat
	packetAdminJoinSecure
	packetAdminAuthResponse
)

// Packets sent by the server.
const (
	packetServerFull packetType = iota + 100
	packetServerBanned
	packetServerError
	packetServerProtocol
	packetServerWelcome
	packetServerNewGame
	packetServerShutdown
	packetServerDate
	packetServerClientJoin
	packetServerClientInfo
	packetServerClientUpdate
	packetServerClientQuit
	packetServerClientError
	packetServerCompanyNew
	packetServerCompanyInfo
	packetServerCompanyUpdate
	packetServerCompanyRemove
	packetServerCompanyEconomy
	packetServerCompanyStats
	packetServerChat
	packetServerRcon
	packetServerConsole
	packetServerCmdNames
	packetServerCmdLoggingOld
	packetServerGameScript
	packetServerRconEnd
	packetServerPong
	packetServerCmdLogging
	packetServerAuthRequest
	packetServerEnableEncryption
)

// Size limits of OpenTTD 15.3 (src/network/core/config.h). The string limits
// are given without the terminating NUL.
const (
	// maxPacketSize is TCP_MTU: the largest frame either side accepts.
	maxPacketSize = 32767

	// MaxPasswordLength is the longest admin_password the server stores; it
	// silently truncates longer ones, so they can never authenticate.
	MaxPasswordLength = 32
	// MaxRconCommandLength is the longest rcon command the server keeps.
	MaxRconCommandLength = 499
	// MaxChatLength is the longest chat message the server keeps.
	MaxChatLength = 899
)

// UpdateType mirrors AdminUpdateType: a category of information the server
// can push or be polled for.
type UpdateType uint8

// Update types.
const (
	UpdateDate UpdateType = iota
	UpdateClientInfo
	UpdateCompanyInfo
	UpdateCompanyEconomy
	UpdateCompanyStats
	UpdateChat
	UpdateConsole
	UpdateCmdNames
	UpdateCmdLogging
	UpdateGameScript
)

// UpdateFrequency is a bit set over OpenTTD's AdminUpdateFrequency, in the
// representation used on the wire.
type UpdateFrequency uint16

// Update frequencies. FrequencyNone cancels a subscription. FrequencyPoll
// only appears in Client.SupportedFrequencies; use Client.Poll to poll.
const (
	FrequencyNone UpdateFrequency = 0
	FrequencyPoll UpdateFrequency = 1 << (iota - 1)
	FrequencyDaily
	FrequencyWeekly
	FrequencyMonthly
	FrequencyQuarterly
	FrequencyAnnually
	FrequencyAutomatic
)

// PollAll asks Client.Poll for every client or every company.
const PollAll uint32 = math.MaxUint32

// Well-known identifiers.
const (
	// ServerClientID is the client ID of the server itself.
	ServerClientID uint32 = 1
	// CompanyJoining is the company ID of a client that is joining to found a
	// new company; a ClientUpdateEvent with the real ID follows.
	CompanyJoining uint8 = 254
	// CompanySpectator is the company ID of clients that are spectating.
	CompanySpectator uint8 = 255
)

// authMethod mirrors NetworkAuthenticationMethod.
type authMethod uint8

const (
	authMethodKeyExchangeOnly authMethod = iota
	authMethodPAKE
	authMethodAuthorizedKey
)

// NetworkErrorCode mirrors OpenTTD's NetworkErrorCode.
type NetworkErrorCode uint8

// Network error codes.
const (
	NetworkErrorGeneral NetworkErrorCode = iota
	NetworkErrorDesync
	NetworkErrorSavegameFailed
	NetworkErrorConnectionLost
	NetworkErrorIllegalPacket
	NetworkErrorNewGRFMismatch
	NetworkErrorNotAuthorized
	NetworkErrorNotExpected
	NetworkErrorWrongRevision
	NetworkErrorNameInUse
	NetworkErrorWrongPassword
	NetworkErrorCompanyMismatch
	NetworkErrorKicked
	NetworkErrorCheater
	NetworkErrorFull
	NetworkErrorTooManyCommands
	NetworkErrorTimeoutPassword
	NetworkErrorTimeoutComputer
	NetworkErrorTimeoutMap
	NetworkErrorTimeoutJoin
	NetworkErrorInvalidClientName
	NetworkErrorNotOnAllowList
	NetworkErrorNoAuthenticationMethodAvailable
)

var networkErrorNames = [...]string{
	"general error",
	"desync",
	"savegame failed",
	"connection lost",
	"illegal packet",
	"NewGRF mismatch",
	"not authorized",
	"not expected",
	"wrong revision",
	"name in use",
	"wrong password",
	"company mismatch",
	"kicked",
	"cheater",
	"server full",
	"too many commands",
	"password timeout",
	"computer timeout",
	"map timeout",
	"join timeout",
	"invalid client name",
	"not on allow list",
	"no authentication method available",
}

// String returns a short English description of the code.
func (c NetworkErrorCode) String() string {
	if int(c) < len(networkErrorNames) {
		return networkErrorNames[c]
	}
	return "unknown error " + strconv.Itoa(int(c))
}

// NetworkAction mirrors OpenTTD's NetworkAction.
type NetworkAction uint8

// Network actions. Only ActionServerMessage, ActionChat, ActionChatCompany
// and ActionChatClient may be sent with Client.SendChat.
const (
	ActionJoin NetworkAction = iota
	ActionLeave
	ActionServerMessage
	ActionChat
	ActionChatCompany
	ActionChatClient
	ActionGiveMoney
	ActionNameChange
	ActionCompanySpectator
	ActionCompanyJoin
	ActionCompanyNew
	ActionKicked
	ActionExternalChat
)

// DestType mirrors OpenTTD's DestType, the audience of a chat message.
type DestType uint8

// Chat destinations.
const (
	DestBroadcast DestType = iota
	DestTeam
	DestClient
)

// Landscape mirrors OpenTTD's LandscapeType.
type Landscape uint8

// Landscapes.
const (
	LandscapeTemperate Landscape = iota
	LandscapeArctic
	LandscapeTropic
	LandscapeToyland
)

// String returns the lower case name of the landscape.
func (l Landscape) String() string {
	switch l {
	case LandscapeTemperate:
		return "temperate"
	case LandscapeArctic:
		return "arctic"
	case LandscapeTropic:
		return "tropic"
	case LandscapeToyland:
		return "toyland"
	default:
		return "unknown landscape " + strconv.Itoa(int(l))
	}
}

// CompanyRemoveReason mirrors AdminCompanyRemoveReason.
type CompanyRemoveReason uint8

// Reasons for the removal of a company.
const (
	CompanyRemovedManually CompanyRemoveReason = iota
	CompanyRemovedAutoclean
	CompanyRemovedBankrupt
)
