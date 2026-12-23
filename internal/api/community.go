package api

import (
	"bytes"
	"io"
	"math"
	"net/http"
	"strconv"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/stats"
)

// ReasonRequest is the optional body of the kick and ban endpoints of a player.
type ReasonRequest struct {
	Reason string `json:"reason"`
}

// BanPlayerResponse answers POST /api/v1/servers/{id}/players/{clientId}/ban.
type BanPlayerResponse struct {
	BannedIP string `json:"bannedIp"` // empty if it could not be told
}

// MovePlayerRequest is the body of
// POST /api/v1/servers/{id}/players/{clientId}/move.
type MovePlayerRequest struct {
	CompanyID *int `json:"companyId"` // required, zero based or 255 for spectators
}

// ResetCompanyRequest is the optional body of
// POST /api/v1/servers/{id}/companies/{companyId}/reset.
type ResetCompanyRequest struct {
	Force bool `json:"force"` // move the players of the company to the spectators first
}

// EvictCompanyResponse answers
// POST /api/v1/servers/{id}/companies/{companyId}/evict.
type EvictCompanyResponse struct {
	Moved int `json:"moved"` // players moved to the spectators
}

// BanIPRequest is the body of POST /api/v1/servers/{id}/bans.
type BanIPRequest struct {
	IP     string `json:"ip"` // address or CIDR range
	Reason string `json:"reason"`
}

// BanListResponse is the ban list of a server.
type BanListResponse struct {
	Bans []string `json:"bans"`
}

// ChatHistoryResponse is the body of GET /api/v1/servers/{id}/chat.
type ChatHistoryResponse struct {
	Messages []server.ChatMessage `json:"messages"` // oldest first
}

// ActivityResponse is a page of the activity log.
type ActivityResponse struct {
	Entries []activity.Entry `json:"entries"` // newest first
}

// nonNil makes an empty list encode as an array rather than null.
func nonNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// decodeOptionalJSON is decodeJSON for a body that may be left out. v is not
// touched without one; otherwise it has to be a JSON object.
func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeDecodeError(w, err)
		return false
	}
	switch trimmed := bytes.TrimLeft(data, " \t\r\n"); {
	case len(trimmed) == 0:
		return true
	case trimmed[0] != '{':
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "request body must be a JSON object")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	return decodeJSON(w, r, v)
}

// pathUint returns the path value name as an unsigned number of at most bits
// bits.
func pathUint(w http.ResponseWriter, r *http.Request, name string, bits int) (uint64, bool) {
	n, err := strconv.ParseUint(r.PathValue(name), 10, bits)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "path parameter "+name+" is not a valid id")
		return 0, false
	}
	return n, true
}

func pathClientID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	n, ok := pathUint(w, r, "clientId", 32)
	return uint32(n), ok
}

// playerAction reads what kicking and banning a player take.
func playerAction(w http.ResponseWriter, r *http.Request) (clientID uint32, reason string, ok bool) {
	clientID, ok = pathClientID(w, r)
	if !ok {
		return 0, "", false
	}
	var req ReasonRequest
	if !decodeOptionalJSON(w, r, &req) {
		return 0, "", false
	}
	return clientID, req.Reason, true
}

func (s *Server) handleKickPlayer(w http.ResponseWriter, r *http.Request) {
	clientID, reason, ok := playerAction(w, r)
	if !ok {
		return
	}
	if err := s.servers.KickPlayer(r.Context(), r.PathValue("id"), clientID, reason); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) handleBanPlayer(w http.ResponseWriter, r *http.Request) {
	clientID, reason, ok := playerAction(w, r)
	if !ok {
		return
	}
	address, err := s.servers.BanPlayer(r.Context(), r.PathValue("id"), clientID, reason)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, BanPlayerResponse{BannedIP: address})
}

func (s *Server) handleMovePlayer(w http.ResponseWriter, r *http.Request) {
	clientID, ok := pathClientID(w, r)
	if !ok {
		return
	}
	var req MovePlayerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.CompanyID == nil || *req.CompanyID < 0 || *req.CompanyID > math.MaxUint8 {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field companyId is required and must be between 0 and 255")
		return
	}
	if err := s.servers.MovePlayer(r.Context(), r.PathValue("id"), clientID, uint8(*req.CompanyID)); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

// writeBans answers with the ban list an operation returned, or with its error.
func (s *Server) writeBans(w http.ResponseWriter, r *http.Request, status int, bans []string, err error) {
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, status, BanListResponse{Bans: nonNil(bans)})
}

func (s *Server) handleListBans(w http.ResponseWriter, r *http.Request) {
	bans, err := s.servers.ListBans(r.Context(), r.PathValue("id"))
	s.writeBans(w, r, http.StatusOK, bans, err)
}

func (s *Server) handleBanIP(w http.ResponseWriter, r *http.Request) {
	var req BanIPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	bans, err := s.servers.BanIP(r.Context(), r.PathValue("id"), req.IP, req.Reason)
	s.writeBans(w, r, http.StatusCreated, bans, err)
}

// handleUnban takes the entry from the query, as CIDR ranges contain a slash.
func (s *Server) handleUnban(w http.ResponseWriter, r *http.Request) {
	ip := r.URL.Query().Get("ip")
	if ip == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "query parameter ip is required")
		return
	}
	bans, err := s.servers.Unban(r.Context(), r.PathValue("id"), ip)
	s.writeBans(w, r, http.StatusOK, bans, err)
}

// handleEconomy answers for the current game, unless the query names another.
func (s *Server) handleEconomy(w http.ResponseWriter, r *http.Request) {
	var gameID int64
	if value := r.URL.Query().Get("game"); value != "" {
		var err error
		if gameID, err = strconv.ParseInt(value, 10, 64); err != nil || gameID <= 0 {
			WriteError(w, http.StatusBadRequest, CodeInvalidInput, "query parameter game is not a valid id")
			return
		}
	}
	economy, err := s.servers.GetEconomy(r.Context(), r.PathValue("id"), gameID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	economy.Companies = nonNil(economy.Companies)
	economy.Games = nonNil(economy.Games)
	economy.History = nonNil(economy.History)
	WriteJSON(w, http.StatusOK, economy)
}

func (s *Server) handleBuildActivity(w http.ResponseWriter, r *http.Request) {
	result, err := s.servers.GetBuildActivity(r.Context(), r.PathValue("id"), stats.Range(r.URL.Query().Get("range")))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	result.Players = nonNil(result.Players)
	result.Buckets = nonNil(result.Buckets)
	WriteJSON(w, http.StatusOK, result)
}

func (s *Server) handleResetCompany(w http.ResponseWriter, r *http.Request) {
	companyID, ok := pathUint(w, r, "companyId", 8)
	if !ok {
		return
	}
	var req ResetCompanyRequest
	if !decodeOptionalJSON(w, r, &req) {
		return
	}
	if err := s.servers.ResetCompany(r.Context(), r.PathValue("id"), uint8(companyID), req.Force); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) handleEvictCompanyPlayers(w http.ResponseWriter, r *http.Request) {
	companyID, ok := pathUint(w, r, "companyId", 8)
	if !ok {
		return
	}
	moved, err := s.servers.EvictCompanyPlayers(r.Context(), r.PathValue("id"), uint8(companyID))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, EvictCompanyResponse{Moved: moved})
}

func (s *Server) handleChatHistory(w http.ResponseWriter, r *http.Request) {
	messages, err := s.servers.ChatHistory(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, ChatHistoryResponse{Messages: nonNil(messages)})
}

func (s *Server) handleSendChat(w http.ResponseWriter, r *http.Request) {
	var req server.SendChatRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	message, err := s.servers.SendChat(r.Context(), r.PathValue("id"), req)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusCreated, message)
}

// activityFilter reads the query parameters of the activity log, all optional.
func activityFilter(w http.ResponseWriter, r *http.Request) (activity.ListFilter, bool) {
	query := r.URL.Query()
	filter := activity.ListFilter{Action: query.Get("action")}
	positive := func(name string, bits int) (int64, bool) {
		if !query.Has(name) {
			return 0, true
		}
		n, err := strconv.ParseInt(query.Get(name), 10, bits)
		if err != nil || n <= 0 {
			WriteError(w, http.StatusBadRequest, CodeInvalidInput, "query parameter "+name+" must be a positive integer")
			return 0, false
		}
		return n, true
	}
	beforeID, ok := positive("beforeId", 64)
	if !ok {
		return activity.ListFilter{}, false
	}
	limit, ok := positive("limit", strconv.IntSize)
	if !ok {
		return activity.ListFilter{}, false
	}
	filter.BeforeID, filter.Limit = beforeID, int(limit)
	return filter, true
}

func (s *Server) handleListActivity(w http.ResponseWriter, r *http.Request) {
	if filter, ok := activityFilter(w, r); ok {
		s.writeActivity(w, r, filter)
	}
}

func (s *Server) handleServerActivity(w http.ResponseWriter, r *http.Request) {
	if filter, ok := activityFilter(w, r); ok {
		filter.ServerID = r.PathValue("id")
		s.writeActivity(w, r, filter)
	}
}

func (s *Server) writeActivity(w http.ResponseWriter, r *http.Request, filter activity.ListFilter) {
	entries, err := s.servers.ListActivity(r.Context(), filter)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, ActivityResponse{Entries: nonNil(entries)})
}
