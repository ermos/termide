#import <Cocoa/Cocoa.h>

extern void termideQuit(void);

@interface TermideQuit : NSObject
- (void)quit:(id)sender;
@end
@implementation TermideQuit
- (void)quit:(id)sender { termideQuit(); }
@end

static TermideQuit *quitTarget;
static __weak NSWindow *termideWindow;

void showButtons(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		for (NSInteger b = NSWindowCloseButton; b <= NSWindowZoomButton; b++) {
			[termideWindow standardWindowButton:b].hidden = NO;
		}
	});
}

void setupWindow(CFTypeRef viewRef) {
	NSView *view = (__bridge NSView *)viewRef;
	dispatch_async(dispatch_get_main_queue(), ^{
		termideWindow = view.window;
		quitTarget = [TermideQuit new];
		// An empty compact toolbar centers the window buttons in our top bar.
		termideWindow.toolbar = [NSToolbar new];
		termideWindow.toolbarStyle = NSWindowToolbarStyleUnifiedCompact;
		termideWindow.titlebarSeparatorStyle = NSTitlebarSeparatorStyleNone;
		NSButton *close = [termideWindow standardWindowButton:NSWindowCloseButton];
		close.target = quitTarget;
		close.action = @selector(quit:);
		for (NSMenuItem *top in NSApp.mainMenu.itemArray) {
			for (NSMenuItem *item in top.submenu.itemArray) {
				if (item.action == @selector(terminate:)) {
					item.target = quitTarget;
					item.action = @selector(quit:);
				}
			}
		}
	});
	showButtons();
}

void setBadge(int count) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[[NSApp dockTile] setBadgeLabel:count > 0 ? [NSString stringWithFormat:@"%d", count] : @""];
	});
}

void bounceDock(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp requestUserAttention:NSInformationalRequest];
	});
}
