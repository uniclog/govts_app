package nativeaudio

import (
	"log"
	"testing"

	"uniclog.io/sonoryx/internal/audio"
)

type testAudioPipeline struct {
	previewPipeline
	active, connected, captureAvailable bool
}

func (s *testAudioPipeline) AudioConnectionState() (bool, bool, bool) {
	return s.active, s.connected, s.captureAvailable
}
func (s *testAudioPipeline) LogAudioDeviceChange() {}

func TestControllerDefaultsToSystemAudioDevices(t *testing.T) {
	controller := NewController(log.Default())
	t.Cleanup(controller.Close)
	selection := controller.DeviceSelection()
	if selection.CaptureID != "" || selection.PlaybackID != "" {
		t.Fatalf("default audio devices = %+v, want empty system-default IDs", selection)
	}
}

func TestControllerSelectsOnlyAvailableAudioDevices(t *testing.T) {
	app := NewController(log.Default())
	t.Cleanup(app.Close)
	status := &testAudioPipeline{captureAvailable: true}
	app.AttachPipeline(status)
	app.listDevices = func() (audio.DeviceList, error) {
		return audio.DeviceList{
			Capture:  []audio.DeviceInfo{{ID: "capture-1", Name: "Microphone"}},
			Playback: []audio.DeviceInfo{{ID: "playback-1", Name: "Speakers"}},
		}, nil
	}

	if err := app.SetCaptureDevice("capture-1"); err != nil {
		t.Fatal(err)
	}
	if err := app.SetPlaybackDevice("playback-1"); err != nil {
		t.Fatal(err)
	}
	if got := app.DeviceSelection(); got.CaptureID != "capture-1" || got.PlaybackID != "playback-1" {
		t.Fatalf("audio device selection = %+v", got)
	}
	if err := app.SetCaptureDevice("missing"); err == nil {
		t.Fatal("unavailable capture device was accepted")
	}
	if err := app.SetPlaybackDevice(""); err != nil {
		t.Fatal(err)
	}
	if got := app.DeviceSelection().PlaybackID; got != "" {
		t.Fatalf("default playback device ID = %q, want empty", got)
	}
}

func TestControllerHotSwitchesAudioDeviceWithoutChangingConnectionState(t *testing.T) {
	app := NewController(log.Default())
	t.Cleanup(app.Close)
	status := &testAudioPipeline{captureAvailable: true}
	app.AttachPipeline(status)
	app.listDevices = func() (audio.DeviceList, error) {
		return audio.DeviceList{Capture: []audio.DeviceInfo{{ID: "capture-1", Name: "Microphone"}}}, nil
	}
	status.active = true
	status.connected = true

	devices := &endpoint{}
	recorder, err := newSwitchableRecorder(audio.DefaultCodecConfig(), "", func(_ audio.CodecConfig, id string) (captureDevice, error) {
		if id == "capture-1" {
			return devices.open(1)
		}
		return devices.open(0)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recorder.Close() })
	app.space = &deviceSession{controller: app, recorder: recorder}

	if err := app.SetCaptureDevice("capture-1"); err != nil {
		t.Fatal(err)
	}
	if got := readOne(t, recorder); got != 1 {
		t.Fatalf("applied capture device = %d", got)
	}
	if _, connected, _ := status.AudioConnectionState(); !connected {
		t.Fatal("device switch changed connection status")
	}
	if got := app.DeviceSelection().CaptureID; got != "capture-1" {
		t.Fatalf("stored capture device = %q", got)
	}
}

func TestCallDeviceFocusAndReturnToSpace(t *testing.T) {
	app := NewController(log.Default())
	t.Cleanup(app.Close)
	app.AttachPipeline(&testAudioPipeline{captureAvailable: true})
	app.listDevices = func() (audio.DeviceList, error) {
		return audio.DeviceList{Capture: []audio.DeviceInfo{{ID: "new"}}}, nil
	}
	newSession := func() *deviceSession {
		devices := &endpoint{}
		recorder, err := newSwitchableRecorder(audio.DefaultCodecConfig(), "", func(_ audio.CodecConfig, id string) (captureDevice, error) {
			if id == "new" {
				return devices.open(2)
			}
			return devices.open(1)
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = recorder.Close() })
		return &deviceSession{controller: app, recorder: recorder}
	}
	app.call = newSession()
	if err := app.SetCaptureDevice("new"); err != nil {
		t.Fatal(err)
	}
	if readOne(t, app.call.recorder) != 2 {
		t.Fatal("call alone did not switch devices")
	}
	if err := app.SetCaptureDevice(""); err != nil {
		t.Fatal(err)
	}
	app.space = newSession()
	app.SetCallFocus(true)
	if err := app.SetCaptureDevice("new"); err != nil {
		t.Fatal(err)
	}
	if readOne(t, app.call.recorder) != 2 || app.space.recorder.deviceID != "" {
		t.Fatal("switch was not directed to the active call")
	}
	app.SetCallFocus(false)
	if readOne(t, app.space.recorder) != 2 {
		t.Fatal("space did not adopt the new device on return")
	}
}

func TestCallTakesExclusiveMicrophoneFromSpace(t *testing.T) {
	app := NewController(log.Default())
	t.Cleanup(app.Close)
	microphone := &endpoint{}
	newSession := func(sample int16) *deviceSession {
		recorder, _ := newSwitchableRecorder(audio.DefaultCodecConfig(), "", func(audio.CodecConfig, string) (captureDevice, error) {
			return microphone.open(sample)
		})
		t.Cleanup(func() { _ = recorder.Close() })
		return &deviceSession{controller: app, recorder: recorder}
	}
	app.space = newSession(1)
	app.call = newSession(2)
	if app.call.recorder.Available() {
		t.Fatal("the call opened a microphone that the space holds")
	}
	app.SetCallFocus(true)
	if !app.call.recorder.Available() || readOne(t, app.call.recorder) != 2 {
		t.Fatal("the call did not get the microphone")
	}
	_ = app.call.recorder.Close()
	app.call = nil
	app.SetCallFocus(false)
	if !app.space.recorder.Available() || readOne(t, app.space.recorder) != 1 {
		t.Fatal("the space did not get the microphone back")
	}
}
