package server

import "fmt"

// The admin ports come from a range of their own (config.Config.AdminPortRange):
// OpenTTD cannot bind the admin port to loopback only, so that range is only
// published for the servers whose admin port other tools are to reach.

const maxPort = 65535

type portRange struct{ start, end int }

func (r portRange) contains(port int) bool { return port >= r.start && port <= r.end }

// allocateGamePort returns requested if it is free, or the first free port of
// games when requested is zero. used holds every game and admin port already
// assigned to a server.
func allocateGamePort(requested int, games portRange, used map[int]bool) (int, error) {
	if requested != 0 {
		if requested < 1 || requested > maxPort {
			return 0, fmt.Errorf("%w: game port must be between 1 and %d, got %d", ErrInvalidInput, maxPort, requested)
		}
		if used[requested] {
			return 0, fmt.Errorf("%w: port %d is already assigned to a server", ErrConflict, requested)
		}
		return requested, nil
	}
	for port := games.start; port <= games.end; port++ {
		if !used[port] {
			return port, nil
		}
	}
	return 0, fmt.Errorf("%w: every game port in %d-%d is taken", ErrNoPortsAvailable, games.start, games.end)
}

// allocateAdminPort returns the first port of admins that is not assigned to a
// server, not the new server's game port and outside the published game range.
func allocateAdminPort(admins, games portRange, used map[int]bool, gamePort int) (int, error) {
	for port := admins.start; port <= admins.end; port++ {
		if port != gamePort && !used[port] && !games.contains(port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("%w: every admin port in %d-%d is taken", ErrNoPortsAvailable, admins.start, admins.end)
}
