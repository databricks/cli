package proxy

import (
	"sync"
	"time"
)

// ConnectionsManager manages concurrent websocket clients and sends a shutdown signal if no
// clients are connected for a specified duration.
type ConnectionsManager struct {
	maxClients          int
	shutdownDelay       time.Duration
	shutdownTimer       *time.Timer
	shutdownTimerMu     sync.Mutex
	disableIdleShutdown bool
	connections         map[string]*proxyConnection
	// Streams this server relays to another server: they count as clients but have no connection here.
	relays        int
	connectionsMu sync.Mutex
	TimedOut      chan bool
}

// ConnectionsManagerOption configures connection lifetime management.
type ConnectionsManagerOption func(*ConnectionsManager)

// WithoutIdleShutdown leaves server lifetime management to the caller.
func WithoutIdleShutdown() ConnectionsManagerOption {
	return func(cm *ConnectionsManager) { cm.disableIdleShutdown = true }
}

func NewConnectionsManager(maxClients int, shutdownDelay time.Duration, options ...ConnectionsManagerOption) *ConnectionsManager {
	cm := &ConnectionsManager{
		maxClients:    maxClients,
		shutdownDelay: shutdownDelay,
		connections:   make(map[string]*proxyConnection),
		TimedOut:      make(chan bool),
	}
	for _, option := range options {
		option(cm)
	}
	cm.startShutdownTimer(shutdownDelay)
	return cm
}

func (cm *ConnectionsManager) Count() int {
	cm.connectionsMu.Lock()
	defer cm.connectionsMu.Unlock()
	return len(cm.connections) + cm.relays
}

// TryAddRelay counts a stream this server passes on to another server as a client, so the idle
// timer and maxClients see it. Call RemoveRelay when the stream ends.
func (cm *ConnectionsManager) TryAddRelay() bool {
	cm.connectionsMu.Lock()
	if len(cm.connections)+cm.relays >= cm.maxClients {
		cm.connectionsMu.Unlock()
		return false
	}
	cm.relays++
	cm.connectionsMu.Unlock()
	cm.cancelShutdownTimer()
	return true
}

// RemoveRelay ends a stream TryAddRelay counted.
func (cm *ConnectionsManager) RemoveRelay() {
	cm.connectionsMu.Lock()
	defer cm.connectionsMu.Unlock()
	cm.relays--
	if len(cm.connections)+cm.relays <= 0 {
		cm.startShutdownTimer(cm.shutdownDelay)
	}
}

func (cm *ConnectionsManager) TryAdd(id string, conn *proxyConnection) bool {
	// Checked and added under one lock, so a relay can't take the last slot in between.
	cm.connectionsMu.Lock()
	if len(cm.connections)+cm.relays >= cm.maxClients {
		cm.connectionsMu.Unlock()
		return false
	}
	cm.connections[id] = conn
	cm.connectionsMu.Unlock()
	cm.cancelShutdownTimer()
	return true
}

func (cm *ConnectionsManager) Get(id string) (*proxyConnection, bool) {
	cm.connectionsMu.Lock()
	defer cm.connectionsMu.Unlock()
	conn, exists := cm.connections[id]
	return conn, exists
}

func (cm *ConnectionsManager) Remove(id string) {
	cm.removeConnection(id)
	count := cm.Count()
	if count <= 0 {
		cm.startShutdownTimer(cm.shutdownDelay)
	}
}

func (cm *ConnectionsManager) removeConnection(id string) {
	cm.connectionsMu.Lock()
	defer cm.connectionsMu.Unlock()
	delete(cm.connections, id)
}

func (cm *ConnectionsManager) ExtendIdleTimeout(delay time.Duration) {
	cm.connectionsMu.Lock()
	defer cm.connectionsMu.Unlock()
	if len(cm.connections)+cm.relays == 0 {
		cm.startShutdownTimer(delay)
	}
}

func (cm *ConnectionsManager) startShutdownTimer(delay time.Duration) {
	if cm.disableIdleShutdown {
		return
	}
	cm.shutdownTimerMu.Lock()
	defer cm.shutdownTimerMu.Unlock()
	if cm.shutdownTimer != nil {
		cm.shutdownTimer.Stop()
	}
	cm.shutdownTimer = time.AfterFunc(delay, func() {
		cm.TimedOut <- true
	})
}

func (cm *ConnectionsManager) cancelShutdownTimer() {
	cm.shutdownTimerMu.Lock()
	defer cm.shutdownTimerMu.Unlock()
	if cm.shutdownTimer != nil {
		cm.shutdownTimer.Stop()
	}
}
