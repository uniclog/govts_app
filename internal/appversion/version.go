package appversion

import (
	"fmt"
	"strconv"
	"strings"

	releaseversion "uniclog.io/sonoryx/version"
)

var release = mustReadRelease()

var (
	ClientVersion        = release.Apps.Desktop
	ServerVersion        = release.Apps.Server
	WebGatewayVersion    = release.Apps.WebGateway
	AndroidVersion       = release.Apps.Android
	MinimumServerVersion = release.MinServerVersion
)

// MinimumHandshakeVersion is the lowest compatibility level accepted by the server.
// It shares the release setting used by clients when requesting a handshake.
var MinimumHandshakeVersion = mustParse(MinimumServerVersion)

// VoiceBundlesMinimumVersion is the first handshake level supporting voice bundles.
// This protocol capability threshold must not track the current release minimum.
const VoiceBundlesMinimumVersion = "0.2.13"

var VoiceBundlesMinimum = mustParse(VoiceBundlesMinimumVersion)

func mustReadRelease() releaseversion.Release {
	config, err := releaseversion.Read()
	if err != nil {
		panic(fmt.Errorf("version/version.json: %w", err))
	}
	for _, field := range []struct{ name, value string }{
		{"apps.desktop", config.Apps.Desktop},
		{"apps.server", config.Apps.Server},
		{"apps.webgateway", config.Apps.WebGateway},
		{"apps.web", config.Apps.Web},
		{"apps.android", config.Apps.Android},
		{"minServerVersion", config.MinServerVersion},
	} {
		if _, err := Parse(field.value); err != nil {
			panic(fmt.Errorf("version/version.json %s: %w", field.name, err))
		}
	}
	minimum := mustParse(config.MinServerVersion)
	if minimum > mustParse(config.Apps.Server) {
		panic("version/version.json: minServerVersion exceeds apps.server")
	}
	if minimum < mustParse(VoiceBundlesMinimumVersion) {
		panic("version/version.json: minServerVersion must support voice bundles")
	}
	return config
}

// Number fits in the existing 32-bit Sequence field of Hello packets.
// Components are encoded as major:8, minor:8, patch:16.
type Number uint32

func mustParse(text string) Number {
	number, err := Parse(text)
	if err != nil {
		panic(err)
	}
	return number
}

func Parse(text string) (Number, error) {
	parts := strings.Split(text, ".")
	if len(parts) != 3 {
		return 0, fmt.Errorf("invalid version %q: expected major.minor.patch", text)
	}
	var values [3]uint64
	limits := [3]uint64{255, 255, 65535}
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil || strconv.FormatUint(value, 10) != part || value > limits[i] {
			return 0, fmt.Errorf("invalid version %q: components must be canonical non-negative integers within 255.255.65535", text)
		}
		values[i] = value
	}
	return Number(values[0]<<24 | values[1]<<16 | values[2]), nil
}

func (n Number) String() string {
	return fmt.Sprintf("%d.%d.%d", uint32(n)>>24, (uint32(n)>>16)&255, uint32(n)&65535)
}
