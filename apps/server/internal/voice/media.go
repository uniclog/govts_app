package voice

import (
	"net"
	"time"

	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/internal/transport/udp"
)

func HandleVoicePacket(
	conn *udp.ServerPacketConn,
	hub *Hub,
	packet protocol.VoicePacket,
	addr *net.UDPAddr,
) error {
	job, err := prepareVoiceRelay(hub, packet, addr, time.Now(), nil)
	if err != nil || len(job.recipients) == 0 {
		return err
	}
	return job.send(conn, hub, nil, nil)
}

