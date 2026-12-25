package friendchat

import (
	"testing"

	"uniclog.io/sonoryx/sdk/network/friends"
)

func TestFileID(t *testing.T) {
	for index := range friends.MaxFiles {
		if number, got, err := parseFileID(fileID(7, index)); err != nil || number != 7 || got != index {
			t.Errorf("%d: %d %d %v", index, number, got, err)
		}
	}
}
