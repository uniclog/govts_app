#pragma once
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

// Echo cancellation for 48 kHz mono PCM in 10 ms frames of 480 samples.
// All calls on one instance must come from one thread.
typedef struct govots_aec3 govots_aec3;

govots_aec3 *govots_aec3_new(void);
void govots_aec3_free(govots_aec3 *aec);
// Both return 0 on success or a WebRTC AudioProcessing error code.
int govots_aec3_render(govots_aec3 *aec, const int16_t *speaker);
int govots_aec3_capture(govots_aec3 *aec, int16_t *microphone);

#ifdef __cplusplus
}
#endif
