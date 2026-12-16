package sonoryx

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/diag"
	"uniclog.io/sonoryx/sdk/internal/sdktest"
)

// fakeDevice is an AudioDevice that records silence at the frame rate and
// keeps what it is asked to play.
type fakeDevice struct {
	mu        sync.Mutex
	stop      chan struct{}
	frames    [][]byte
	playing   bool
	capturing bool
}

func (d *fakeDevice) StartCapture() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stop = make(chan struct{})
	d.capturing = true
	return nil
}

func (d *fakeDevice) ReadFrame() ([]byte, error) {
	d.mu.Lock()
	stop := d.stop
	if len(d.frames) > 0 {
		frame := d.frames[0]
		d.frames = d.frames[1:]
		d.mu.Unlock()
		return frame, nil
	}
	d.mu.Unlock()
	select {
	case <-stop:
		return nil, errors.New("capture stopped")
	case <-time.After(20 * time.Millisecond):
		return make([]byte, FrameBytes), nil
	}
}

func (d *fakeDevice) StopCapture() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.capturing {
		close(d.stop)
		d.capturing = false
	}
	return nil
}

func (d *fakeDevice) StartPlayback() error {
	d.mu.Lock()
	d.playing = true
	d.mu.Unlock()
	return nil
}

func (d *fakeDevice) WriteFrame(pcm []byte) error {
	if len(pcm) != FrameBytes {
		return errors.New("short frame")
	}
	time.Sleep(time.Millisecond)
	return nil
}

func (d *fakeDevice) SetDeafened(bool) error { return nil }
func (d *fakeDevice) StopPlayback() error    { return nil }

func TestRecorderSplitsAndJoinsFrames(t *testing.T) {
	device := &fakeDevice{}
	adapter := &deviceAdapter{device: device}
	format := sdk.DefaultAudioFormat()
	recorder, err := adapter.OpenRecorder(format)
	if err != nil {
		t.Fatal(err)
	}
	defer recorder.Close()
	// Two frames of a ramp; reads of other sizes must see the samples in order.
	var want []int16
	for f := range 2 {
		samples := make([]int16, FrameSamples)
		for i := range samples {
			samples[i] = int16(f*FrameSamples + i - 1000)
		}
		want = append(want, samples...)
		device.frames = append(device.frames, encodePCM(samples, nil))
	}
	var got []int16
	for _, size := range []int{700, 700, 520} {
		buffer := make([]int16, size)
		n, err := recorder.Read(buffer)
		if err != nil || n != size {
			t.Fatalf("read %d = %d, %v", size, n, err)
		}
		got = append(got, buffer...)
	}
	if !slices.Equal(got, want) {
		t.Fatal("samples changed or reordered across frame boundaries")
	}
}

func TestRecorderReportsAvailability(t *testing.T) {
	adapter := &deviceAdapter{device: &fakeDevice{}}
	recorder, err := adapter.OpenRecorder(sdk.DefaultAudioFormat())
	if err != nil {
		t.Fatal(err)
	}
	availability, ok := recorder.(sdk.CaptureAvailability)
	if !ok {
		t.Fatal("recorder does not report availability")
	}
	var seen []bool
	availability.SetAvailabilityHandler(func(v bool) { seen = append(seen, v) })
	adapter.setCaptureAvailable(false)
	adapter.setCaptureAvailable(false)
	adapter.setCaptureAvailable(true)
	if !slices.Equal(seen, []bool{false, true}) || !availability.Available() {
		t.Fatalf("availability changes = %v", seen)
	}
	_ = recorder.Close()
	adapter.setCaptureAvailable(false)
	if len(seen) != 2 {
		t.Fatal("a closed recorder still reports changes")
	}
}

func TestRejectsOtherFormats(t *testing.T) {
	adapter := &deviceAdapter{device: &fakeDevice{}}
	if _, err := adapter.OpenPlayer(sdk.AudioFormat{SampleRate: 44100, Channels: 1, SamplesPerFrame: 882}); err == nil {
		t.Fatal("44.1 kHz accepted")
	}
}

type memoryKeys struct{ seed []byte }

func (k *memoryKeys) LoadSeed() ([]byte, error) { return k.seed, nil }
func (k *memoryKeys) SaveSeed(seed []byte) error {
	k.seed = slices.Clone(seed)
	return nil
}

type recordingListener struct {
	states chan sdk.State
	events chan diag.Event
}

func (l *recordingListener) OnStateChanged(stateJSON string) {
	var state sdk.State
	if err := json.Unmarshal([]byte(stateJSON), &state); err == nil {
		select {
		case l.states <- state:
		default:
		}
	}
}

func (l *recordingListener) OnEvent(eventJSON string) {
	var event diag.Event
	if err := json.Unmarshal([]byte(eventJSON), &event); err == nil {
		select {
		case l.events <- event:
		default:
		}
	}
}

func (l *recordingListener) OnMemberJoined(string)     {}
func (l *recordingListener) OnServerKeyChanged(string) {}
func (l *recordingListener) OnFilesChanged(string)     {}

func TestMobileClientConnectsAndChats(t *testing.T) {
	server := sdktest.StartServer(t)
	device := &fakeDevice{}
	keys := &memoryKeys{}
	listener := &recordingListener{states: make(chan sdk.State, 64), events: make(chan diag.Event, 64)}
	client, err := NewClient(t.TempDir(), device, keys, listener)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Connect("Phone", server, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(20 * time.Second)
	var state sdk.State
	for state.Status != sdk.StatusConnected || state.ChannelID == 0 {
		select {
		case state = <-listener.states:
		case <-deadline:
			t.Fatalf("not connected: %s, %q", client.LastError(), client.State())
		}
	}
	if len(keys.seed) != sdk.SeedSize {
		t.Fatal("seed was not saved to the key store")
	}
	select {
	case <-listener.events:
	case <-deadline:
		t.Fatal("no event log entry reached the listener")
	}

	request := `{"operation":"send","target":{"kind":"channel","id":"` + jsonID(state.ChannelID) + `"},"text":"from the phone","clientId":"0123456789abcdef0123456789abcdef"}`
	if _, err := client.Chat(request); err != nil {
		t.Fatal(err)
	}
	pageJSON, err := client.Chat(`{"operation":"history","target":{"kind":"channel","id":"` + jsonID(state.ChannelID) + `"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var page chat.Page
	if err := json.Unmarshal([]byte(pageJSON), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Text != "from the phone" {
		t.Fatalf("history = %s", pageJSON)
	}
	if err := client.JoinChannel("not a number"); err == nil {
		t.Fatal("a malformed channel ID was accepted")
	}

	device.mu.Lock()
	playing := device.playing
	device.mu.Unlock()
	if !playing {
		t.Fatal("the session never started playback")
	}
}

func jsonID(id uint64) string {
	data, _ := json.Marshal(struct {
		ID uint64 `json:"id,string"`
	}{id})
	var out struct{ ID string }
	_ = json.Unmarshal(data, &out)
	return out.ID
}
