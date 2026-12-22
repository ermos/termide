#import <Cocoa/Cocoa.h>

extern void termideQuit(void);
extern void termideStop(void);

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

static _Atomic bool overTitleBar;

void setOverTitleBar(int over) { overTitleBar = over; }

// doubleClick does what the system settings ask for on a title bar.
static void doubleClick(void) {
	NSString *action = [NSUserDefaults.standardUserDefaults stringForKey:@"AppleActionOnDoubleClick"];
	if ([action isEqualToString:@"Minimize"]) {
		[termideWindow miniaturize:nil];
	} else if (![action isEqualToString:@"None"]) {
		[termideWindow zoom:nil];
	}
}

static void addWindowMenu(void) {
	NSMenu *menu = [[NSMenu alloc] initWithTitle:@"Window"];
	// Without the usual ⌘M, which sends a terminal to the shelf.
	[menu addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@""];
	[menu addItemWithTitle:@"Zoom" action:@selector(performZoom:) keyEquivalent:@""];
	NSMenuItem *item = [NSMenuItem new];
	item.submenu = menu;
	[NSApp.mainMenu addItem:item];
	NSApp.windowsMenu = menu;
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
		// Brings back the last size and position, and records the next ones.
		[termideWindow setFrameAutosaveName:@"main"];
		// Gio starts dragging on the first click and never reports the second.
		[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown handler:^NSEvent *(NSEvent *e) {
			if (e.window != termideWindow || e.clickCount != 2 || !overTitleBar) {
				return e;
			}
			doubleClick();
			return nil;
		}];
		// The Dock and the end of the session quit without asking us first.
		[NSNotificationCenter.defaultCenter addObserverForName:NSApplicationWillTerminateNotification object:nil queue:nil usingBlock:^(NSNotification *n) {
			termideStop();
		}];
		addWindowMenu();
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

int reduceMotion(void) { return NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion; }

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
