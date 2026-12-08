//go:build darwin

package main

import "agenux-cli/internal/identity"

func peerUID(fd int)(uint32,error){return identity.PeerUID(fd)}
