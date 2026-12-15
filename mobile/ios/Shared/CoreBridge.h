#import <Core/Core.h>

// Preserve Go's (nil, nil) packet timeout. A throwing Swift import may
// interpret nil as failure. An empty packet means poll again, nil means stop.
static inline NSData * _Nullable FRPReadPacket(CoreEngine * _Nonnull engine) {
    NSError *error = nil;
    NSData *packet = [engine readPacket:200 error:&error];
    if (error) return nil;
    return packet ?: [NSData data];
}
