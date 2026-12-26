#include "aec3.h"

#include <new>

#include "api/audio/audio_processing.h"

struct govots_aec3 {
    rtc::scoped_refptr<webrtc::AudioProcessing> apm;
};

static const webrtc::StreamConfig format(48000, 1);

govots_aec3 *govots_aec3_new(void) {
    webrtc::AudioProcessing::Config config;
    config.echo_canceller.enabled = true;
    auto *aec = new (std::nothrow) govots_aec3;
    if (!aec) return nullptr;
    aec->apm = webrtc::AudioProcessingBuilder().SetConfig(config).Create();
    if (!aec->apm) {
        delete aec;
        return nullptr;
    }
    return aec;
}

void govots_aec3_free(govots_aec3 *aec) { delete aec; }

int govots_aec3_render(govots_aec3 *aec, const int16_t *speaker) {
    int16_t unused[480];
    return aec->apm->ProcessReverseStream(speaker, format, format, unused);
}

int govots_aec3_capture(govots_aec3 *aec, int16_t *microphone) {
    return aec->apm->ProcessStream(microphone, format, format, microphone);
}
