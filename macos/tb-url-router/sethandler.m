// Reads or sets the default handler for http and https.
// Usage: tb-router-sethandler [--check | --reset]
#import <Cocoa/Cocoa.h>

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        NSString *mode = argc > 1 ? [NSString stringWithUTF8String:argv[1]] : @"--set";
        NSArray<NSString *> *schemes = @[@"http", @"https"];
        NSString *bundle = @"com.aviralmansingka.tb-url-router";

        if ([mode isEqualToString:@"--check"]) {
            for (NSString *scheme in schemes) {
                CFStringRef handler = LSCopyDefaultHandlerForURLScheme((__bridge CFStringRef)scheme);
                NSString *name = handler ? (__bridge_transfer NSString *)handler : @"none";
                printf("%s: %s\n", scheme.UTF8String, name.UTF8String);
            }
            return 0;
        }

        if ([mode isEqualToString:@"--reset"]) bundle = @"com.google.Chrome";

        int failures = 0;
        for (NSString *scheme in schemes) {
            OSStatus status = LSSetDefaultHandlerForURLScheme((__bridge CFStringRef)scheme,
                                                            (__bridge CFStringRef)bundle);
            if (status != noErr) {
                fprintf(stderr, "set-default failed for %s: %d\n", scheme.UTF8String, (int)status);
                failures += 1;
            }
        }
        printf("default handler set to %s for http, https\n", bundle.UTF8String);
        return failures == 0 ? 0 : 1;
    }
}
