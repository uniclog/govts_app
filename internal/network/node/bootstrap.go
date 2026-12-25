package node

import (
	"errors"
	"log"
	"math/rand/v2"

	"uniclog.io/sonoryx/internal/network"
)

// register tells a bootstrap about this server now and then and learns of
// others from it. The connection does not make them neighbours: bootstraps
// would otherwise hold the whole network together, and it would fall apart
// without them.
func (n *Node) register(bootstrap network.Relay) {
	pause, failed := n.timing.retryMin, false
	for {
		err := n.registerOnce(bootstrap)
		if n.ctx.Err() != nil {
			return
		}
		wait := n.timing.register
		if err != nil {
			if !failed {
				log.Printf("network: cannot register at bootstrap %s, trying again: %v", bootstrap.Addr, err)
			}
			wait, pause = pause, min(pause*2, n.timing.retryMax)
		} else {
			if failed {
				log.Printf("network: registered at bootstrap %s", bootstrap.Addr)
			}
			pause = n.timing.retryMin
		}
		failed = err != nil
		n.mu.Lock()
		n.registered[bootstrap.ID] = !failed
		n.mu.Unlock()
		n.sleep(wait + rand.N(wait/10+1)) // not all servers at once
	}
}

func (n *Node) registerOnce(bootstrap network.Relay) error {
	p := n.peer(bootstrap.ID)
	if p == nil {
		var err error
		p, err = n.open(n.ctx, bootstrap, false, true)
		if errors.Is(err, errAlreadyConnected) {
			p = n.peer(bootstrap.ID)
		}
		if p == nil {
			return errors.Join(err, n.ctx.Err())
		}
	}
	err := n.announce(p, p.seenAt)
	if err == nil {
		err = n.askPeers(p)
	}
	n.mu.Lock()
	if err == nil && n.known.servers[bootstrap.ID] == nil {
		err = errors.New("it does not know its own address yet") // it is asking us now
	}
	done := p.visit && p.outgoing && !p.carried
	n.mu.Unlock()
	if done {
		p.conn.Close("registered")
	}
	return err
}
