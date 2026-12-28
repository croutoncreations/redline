#import <Foundation/Foundation.h>
@import RedlineCore;

NS_ASSUME_NONNULL_BEGIN
typedef NSString * _Nonnull (^RLRelayHandler)(NSString * _Nullable method,
    NSString * _Nullable path, NSString * _Nullable body, BOOL full,
    NSError * _Nullable * _Nullable error);

// Swift imports gomobile's Do and DoFull with colliding names. Keep these
// exact Objective-C selectors here so header-preserving pairing is unambiguous.
@interface RLRelayFallback : NSObject <CoreRelayFallback, CoreRelayFallbackFull>
- (instancetype)initWithHandler:(RLRelayHandler)handler;
@end
NS_ASSUME_NONNULL_END
