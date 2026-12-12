// The pieces of the window's grouped form, as System Settings draws it: rounded groups of
// rows with an icon, a title, an optional detail and a control at the end.
#ifndef UCU_FORM_H
#define UCU_FORM_H

#import <AppKit/AppKit.h>

static const CGFloat kRowPad = 12, kGroupRadius = 10;

// A row of a group. A selectable row highlights when clicked, for the list's "−" button;
// hoverView shows only while the pointer is over the row.
@interface UCURow : NSStackView
@property(nonatomic, copy) NSString *key;
@property(nonatomic, copy) void (^onSelect)(UCURow *row);
@property(nonatomic) BOOL selected;
@property(nonatomic) NSView *hoverView;
@property(nonatomic, weak) NSStackView *text; // the title and what is under it
- (void)setHovering:(BOOL)on;
@end

UCURow *ucu_row(NSView *leading, NSString *title, NSString *detail, NSView *trailing);
NSView *ucu_group(NSArray<NSView *> *rows); // the rounded group behind a section's rows
NSView *ucu_mono(NSString *symbol);         // a symbol in the icon column
NSView *ucu_state(NSString *text);          // "✓ 已允许": a state, quieter than a button

#endif
