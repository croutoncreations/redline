#import "RelayFallbackBridge.h"

@implementation RLRelayFallback {
    RLRelayHandler _handler;
}
- (instancetype)initWithHandler:(RLRelayHandler)handler {
    if ((self = [super init])) { _handler = [handler copy]; }
    return self;
}
- (NSString *)do:(NSString *)method path:(NSString *)path body:(NSString *)body error:(NSError **)error {
    return _handler(method, path, body, NO, error);
}
- (NSString *)doFull:(NSString *)method path:(NSString *)path body:(NSString *)body error:(NSError **)error {
    return _handler(method, path, body, YES, error);
}
@end
