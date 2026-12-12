#import "uikit.h"

BOOL ucu_is_dark(NSAppearance *appearance) {
    return [[appearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]]
               isEqualToString:NSAppearanceNameDarkAqua];
}

NSPanel *ucu_floating_panel(Class panelClass, NSRect frame, NSWindowLevel level, NSWindowCollectionBehavior behavior) {
    NSPanel *p = [[panelClass alloc] initWithContentRect:frame styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                                 backing:NSBackingStoreBuffered defer:NO];
    p.opaque = NO;
    p.backgroundColor = NSColor.clearColor;
    p.hasShadow = YES;
    p.level = level;
    p.hidesOnDeactivate = NO;
    p.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary |
                           NSWindowCollectionBehaviorIgnoresCycle | behavior;
    return p;
}

@implementation UCUFlippedView
- (BOOL)isFlipped { return YES; }
@end

NSView *ucu_icon_view(NSImage *image, CGFloat side) {
    NSImageView *v = [NSImageView imageViewWithImage:image ?: [NSImage new]];
    v.imageScaling = NSImageScaleProportionallyUpOrDown;
    [v.widthAnchor constraintEqualToConstant:side].active = YES;
    [v.heightAnchor constraintEqualToConstant:side].active = YES;
    return v;
}

NSView *ucu_mono_sized(NSString *symbol, CGFloat side) {
    NSImageView *v = ucu_symbol(symbol, side * 0.68, NSColor.secondaryLabelColor);
    [v.widthAnchor constraintEqualToConstant:side].active = YES;
    [v.heightAnchor constraintEqualToConstant:side].active = YES;
    return v;
}

NSView *ucu_thing_icon(NSString *icon, CGFloat side) {
    if ([icon hasPrefix:@"/"]) return ucu_icon_view([NSWorkspace.sharedWorkspace iconForFile:icon], side);
    return ucu_mono_sized(icon.length ? icon : @"app.dashed", side);
}

@implementation UCUButton
+ (instancetype)buttonWithTitle:(NSString *)title target:(id)target action:(SEL)action {
    UCUButton *b = [super buttonWithTitle:title target:target action:action];
    b.bezelStyle = NSBezelStylePush;
    return b;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
@end

NSView *ucu_glass(CGFloat radius, NSView *content) {
    content.translatesAutoresizingMaskIntoConstraints = NO;
    if (@available(macOS 26.0, *)) {
        NSGlassEffectView *g = [NSGlassEffectView new];
        g.cornerRadius = radius;
        g.contentView = content;
        // Nothing past the rounded corners, or the window's shadow takes the rectangle.
        g.wantsLayer = YES;
        g.layer.cornerRadius = radius;
        g.layer.cornerCurve = kCACornerCurveContinuous;
        g.layer.masksToBounds = YES;
        return g;
    }
    NSVisualEffectView *v = [NSVisualEffectView new];
    v.material = NSVisualEffectMaterialPopover;
    v.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    v.state = NSVisualEffectStateActive;
    v.wantsLayer = YES;
    v.layer.cornerRadius = radius;
    v.layer.masksToBounds = YES;
    [v addSubview:content];
    [NSLayoutConstraint activateConstraints:@[
        [content.leadingAnchor constraintEqualToAnchor:v.leadingAnchor], [content.trailingAnchor constraintEqualToAnchor:v.trailingAnchor],
        [content.topAnchor constraintEqualToAnchor:v.topAnchor], [content.bottomAnchor constraintEqualToAnchor:v.bottomAnchor],
    ]];
    return v;
}

// The size the glass needs: its content's, which the glass itself does not report.
NSSize ucu_glass_fitting(NSView *glass) {
    if (@available(macOS 26.0, *))
        if ([glass isKindOfClass:NSGlassEffectView.class]) return ((NSGlassEffectView *)glass).contentView.fittingSize;
    return glass.subviews.firstObject.fittingSize;
}

// The Han ideographs: the unified blocks with their extensions, and the compatibility ones.
static NSCharacterSet *ucu_han(void) {
    static NSCharacterSet *han;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSMutableCharacterSet *s = [NSMutableCharacterSet new];
        [s addCharactersInRange:NSMakeRange(0x3400, 0x4DBF - 0x3400 + 1)];   // extension A
        [s addCharactersInRange:NSMakeRange(0x4E00, 0x9FFF - 0x4E00 + 1)];   // unified
        [s addCharactersInRange:NSMakeRange(0xF900, 0xFAFF - 0xF900 + 1)];   // compatibility
        [s addCharactersInRange:NSMakeRange(0x20000, 0x323AF - 0x20000 + 1)]; // extensions B to H
        han = s;
    });
    return han;
}

// Joins the characters of each Chinese word with WORD JOINER, so a line can break between
// words only. Words come from the system's word segmentation, asked only for text that
// has Chinese in it.
NSString *ucu_keep_words(NSString *text) {
    if ([text rangeOfCharacterFromSet:ucu_han()].location == NSNotFound) return text ?: @"";
    static CFLocaleRef zh;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ zh = CFLocaleCreate(NULL, CFSTR("zh_CN")); });
    CFStringTokenizerRef tok = CFStringTokenizerCreate(NULL, (__bridge CFStringRef)text, CFRangeMake(0, (CFIndex)text.length),
                                                       kCFStringTokenizerUnitWordBoundary, zh);
    NSMutableString *out = [NSMutableString stringWithCapacity:text.length + 16];
    NSUInteger done = 0;
    while (CFStringTokenizerAdvanceToNextToken(tok) != kCFStringTokenizerTokenNone) {
        CFRange r = CFStringTokenizerGetCurrentTokenRange(tok);
        if ((NSUInteger)r.location > done) [out appendString:[text substringWithRange:NSMakeRange(done, (NSUInteger)r.location - done)]];
        NSString *word = [text substringWithRange:NSMakeRange((NSUInteger)r.location, (NSUInteger)r.length)];
        __block BOOL first = YES;
        [word enumerateSubstringsInRange:NSMakeRange(0, word.length) options:NSStringEnumerationByComposedCharacterSequences
                              usingBlock:^(NSString *ch, NSRange a, NSRange b, BOOL *stop) {
            BOOL han = [ch rangeOfCharacterFromSet:ucu_han()].location == 0;
            if (!first && han) [out appendString:@"\u2060"];
            [out appendString:ch];
            first = !han; // only between two Chinese characters
        }];
        done = (NSUInteger)(r.location + r.length);
    }
    if (done < text.length) [out appendString:[text substringFromIndex:done]];
    CFRelease(tok);
    return out;
}

// A label whose line breaks are steered by joiners; accessibility reads the text as written.
@interface UCULabel : NSTextField
@property(nonatomic, copy) NSString *plain;
@end
@implementation UCULabel
- (id)accessibilityValue { return self.plain ?: [super accessibilityValue]; }
@end

NSTextField *ucu_text(NSString *text, CGFloat size, NSFontWeight weight, NSColor *color) {
    NSTextField *l = [NSTextField labelWithString:text ?: @""];
    l.font = [NSFont systemFontOfSize:size weight:weight];
    l.textColor = color;
    return l;
}

NSTextField *ucu_wrapping_label(NSString *text, CGFloat size, NSColor *color, CGFloat width) {
    UCULabel *l = [UCULabel wrappingLabelWithString:ucu_keep_words(text)];
    l.plain = text ?: @"";
    l.font = [NSFont systemFontOfSize:size];
    l.textColor = color;
    l.preferredMaxLayoutWidth = width;
    l.selectable = NO;
    return l;
}

NSImageView *ucu_symbol(NSString *name, CGFloat pointSize, NSColor *color) {
    NSImageView *v = [NSImageView imageViewWithImage:[NSImage imageWithSystemSymbolName:name accessibilityDescription:nil] ?: [NSImage new]];
    v.symbolConfiguration = [NSImageSymbolConfiguration configurationWithPointSize:pointSize weight:NSFontWeightRegular];
    v.contentTintColor = color;
    return v;
}
