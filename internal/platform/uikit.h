// Shared pieces of ucu's native UI: system buttons that answer the first click, Liquid
// Glass surfaces, labels that break Chinese text between words, monochrome symbols.
#ifndef UCU_UIKIT_H
#define UCU_UIKIT_H

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>

// A system push button. It takes the first click, even in a panel that never becomes key.
@interface UCUButton : NSButton
+ (instancetype)buttonWithTitle:(NSString *)title target:(id)target action:(SEL)action;
@end

// A glass surface with rounded corners holding content: NSGlassEffectView on macOS 26 and
// later, a frosted NSVisualEffectView before.
NSView *ucu_glass(CGFloat radius, NSView *content);
NSSize ucu_glass_fitting(NSView *glass);

NSTextField *ucu_text(NSString *text, CGFloat size, NSFontWeight weight, NSColor *color);
NSTextField *ucu_wrapping_label(NSString *text, CGFloat size, NSColor *color, CGFloat width);

// Text whose lines break between Chinese words, never inside one.
NSString *ucu_keep_words(NSString *text);

// An SF Symbol in one color.
NSImageView *ucu_symbol(NSString *name, CGFloat pointSize, NSColor *color);

BOOL ucu_is_dark(NSAppearance *appearance);

// A borderless, clear panel that floats on every Space, also over full-screen apps, and
// does not activate ucu: the menu bar item's panel, the banners. behavior adds to that.
NSPanel *ucu_floating_panel(Class panelClass, NSRect frame, NSWindowLevel level, NSWindowCollectionBehavior behavior);

// A view measured from the top, for content that keeps its place as it grows. Its backing
// layer gets top-left geometry too (geometryFlipped set on the layer itself is overridden
// by AppKit).
@interface UCUFlippedView : NSView
@end

// An image at a fixed square size.
NSView *ucu_icon_view(NSImage *image, CGFloat side);
// A symbol in grey at a fixed square size, in the icon column of a row.
NSView *ucu_mono_sized(NSString *symbol, CGFloat side);
// An app's icon by its bundle path, or a monochrome symbol by name.
NSView *ucu_thing_icon(NSString *icon, CGFloat side);

#endif
