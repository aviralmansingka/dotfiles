// TB URL Router: receives http/https URLs from LaunchServices and hands each
// one to the tb-router script. The script decides between a Rex floating layer
// (terminal-browser) and the fallback browser, so this app stays tiny.
#import <Cocoa/Cocoa.h>

static NSUInteger gHandled = 0;
static BOOL gQuitScheduled = NO;

static void fallbackOpen(NSString *url) {
    NSTask *task = [NSTask new];
    task.executableURL = [NSURL fileURLWithPath:@"/usr/bin/open"];
    task.arguments = @[@"-a", @"Google Chrome", url];
    [task launchAndReturnError:NULL];
}

static void route(NSString *url) {
    NSString *router = NSProcessInfo.processInfo.environment[@"TB_ROUTER_BIN"];
    if (router.length == 0) {
        router = [NSHomeDirectory() stringByAppendingPathComponent:@".local/bin/tb-router"];
    }
    if (![[NSFileManager defaultManager] isExecutableFileAtPath:router]) {
        fallbackOpen(url);
        return;
    }
    NSTask *task = [NSTask new];
    task.executableURL = [NSURL fileURLWithPath:@"/bin/sh"];
    task.arguments = @[@"-c", @"exec \"$0\" \"$1\"", router, url];
    NSError *error = nil;
    if (![task launchAndReturnError:&error]) fallbackOpen(url);
}

static void scheduleQuit(void) {
    if (gQuitScheduled) return;
    gQuitScheduled = YES;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1.5 * NSEC_PER_SEC)),
                   dispatch_get_main_queue(), ^{ [NSApp terminate:nil]; });
}

@interface AppDelegate : NSObject <NSApplicationDelegate>
@end

@implementation AppDelegate

- (void)applicationWillFinishLaunching:(NSNotification *)note {
    NSAppleEventManager *manager = [NSAppleEventManager sharedAppleEventManager];
    [manager setEventHandler:self
                 andSelector:@selector(handleGetURL:withReply:)
               forEventClass:kInternetEventClass
                  andEventID:kAEGetURL];
    // Double-clicking an .html file arrives as an open-document event, not as a
    // URL event, so both paths must route through tb-router.
    [manager setEventHandler:self
                 andSelector:@selector(handleOpenDocuments:withReply:)
               forEventClass:kCoreEventClass
                  andEventID:kAEOpenDocuments];
}

- (void)applicationDidFinishLaunching:(NSNotification *)note {
    // A launch without a URL event must not leave a helper running.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(2.5 * NSEC_PER_SEC)),
                   dispatch_get_main_queue(), ^{
        if (gHandled == 0) [NSApp terminate:nil];
    });
}

- (void)handleOpenDocuments:(NSAppleEventDescriptor *)event withReply:(NSAppleEventDescriptor *)reply {
    NSAppleEventDescriptor *list = [event paramDescriptorForKeyword:keyDirectObject];
    for (NSInteger index = 1; index <= list.numberOfItems; index++) {
        NSAppleEventDescriptor *item = [list descriptorAtIndex:index];
        NSURL *fileURL = [NSURL URLWithString:item.stringValue];
        if (fileURL.isFileURL) {
            gHandled += 1;
            route(fileURL.absoluteString);
        }
    }
    if (gHandled > 0) scheduleQuit();
}

- (void)handleGetURL:(NSAppleEventDescriptor *)event withReply:(NSAppleEventDescriptor *)reply {
    NSString *url = [[event paramDescriptorForKeyword:keyDirectObject] stringValue];
    if (url.length == 0) return;
    gHandled += 1;
    route(url);
    scheduleQuit();
}

@end

int main(void) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        AppDelegate *delegate = [AppDelegate new];
        app.delegate = delegate;
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        [app run];
    }
    return 0;
}
