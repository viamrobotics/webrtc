// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js

package webrtc

import (
	"net"
	"testing"
	"time"

	"github.com/pion/transport/v5/test"
	"github.com/pion/turn/v5"
	"github.com/stretchr/testify/require"
	"github.com/viamrobotics/ice/v4"
)

func TestTCPRelayConnection(t *testing.T) {
	t.Cleanup(test.CheckRoutines(t))
	defer test.TimeOut(time.Second * 30).Stop()

	const (
		realm    = "pion.ly"
		username = "user"
		password = "pass"
	)

	listener, err := net.Listen("tcp4", "127.0.0.1:0") //nolint:noctx
	require.NoError(t, err)
	server, err := turn.NewServer(turn.ServerConfig{
		Realm: realm,
		AuthHandler: func(ra *turn.RequestAttributes) (string, []byte, bool) {
			return ra.Username, turn.GenerateAuthKey(ra.Username, ra.Realm, password), true
		},
		ListenerConfigs: []turn.ListenerConfig{{
			Listener:              listener,
			RelayAddressGenerator: &turn.RelayAddressGeneratorNone{Address: "127.0.0.1"},
			PermissionHandler:     func(net.Addr, net.IP) bool { return true },
		}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Close()) })

	newPeer := func(networkTypes []NetworkType, config Configuration) *PeerConnection {
		settingEngine := SettingEngine{}
		settingEngine.SetIPFilter(net.IP.IsLoopback)
		settingEngine.SetIncludeLoopbackCandidate(true)
		settingEngine.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
		settingEngine.SetNetworkTypes(networkTypes)
		settingEngine.SetUseTCPAllocationsForLocalRelayCandidates(true)
		pc, pcErr := NewAPI(WithSettingEngine(settingEngine)).NewPeerConnection(config)
		require.NoError(t, pcErr)

		return pc
	}
	iceServers := []ICEServer{{
		URLs:       []string{"turn:" + listener.Addr().String() + "?transport=tcp"},
		Username:   username,
		Credential: password,
	}}
	relayPC := newPeer(nil, Configuration{ICEServers: iceServers, ICETransportPolicy: ICETransportPolicyRelay})
	peerPC := newPeer([]NetworkType{NetworkTypeTCP4}, Configuration{ICEServers: iceServers})
	defer closePairNow(t, relayPC, peerPC)

	// The peer creates these once it knows the relay, before or after it completes its description.
	activeCandidates := make(chan ICECandidateInit, 10)
	peerPC.OnICECandidate(func(candidate *ICECandidate) {
		if candidate != nil && candidate.TCPType == ice.TCPTypeActive.String() {
			activeCandidates <- candidate.ToJSON()
		}
	})

	connected := untilConnectionState(PeerConnectionStateConnected, relayPC, peerPC)
	require.NoError(t, signalPair(relayPC, peerPC))
	for isConnected := false; !isConnected; {
		select {
		case candidate := <-activeCandidates:
			require.NoError(t, relayPC.AddICECandidate(candidate))
		case <-connected:
			isConnected = true
		}
	}

	pair, err := relayPC.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	require.NoError(t, err)
	require.Equal(t, ICECandidateTypeRelay, pair.Local.Typ)
	require.Equal(t, ICEProtocolTCP, pair.Local.Protocol)
}

func TestICECandidateTCPTypeToICE(t *testing.T) {
	for _, typ := range []ICECandidateType{ICECandidateTypeSrflx, ICECandidateTypeRelay} {
		candidate, err := ICECandidate{
			Address: "192.0.2.1", Protocol: ICEProtocolTCP, Port: 9, Typ: typ, TCPType: ice.TCPTypeActive.String(),
		}.ToICE()
		require.NoError(t, err)
		require.Equal(t, ice.TCPTypeActive, candidate.TCPType())
	}
}
