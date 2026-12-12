// The window's controller, shared by window.m (the page) and approvals.m (the apps and
// websites agents may always or never use).
#ifndef UCU_WINDOW_INTERNAL_H
#define UCU_WINDOW_INTERNAL_H

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import "form.h"

static const CGFloat kWidth = 580, kPad = 20;

@interface UCUMainWindow : NSObject <NSWindowDelegate, NSTextFieldDelegate>
@property(nonatomic) NSWindow *window;
@property(nonatomic) NSStackView *content;
@property(nonatomic) NSTimer *poll;
@property(nonatomic) BOOL autoRequest;
@property(nonatomic) NSMutableSet *requested;
@property(nonatomic) NSData *shown; // what was last drawn, to redraw on change only
@property(nonatomic) BOOL menuOpen; // a pop-up button's menu is open: redrawing would close it
@property(nonatomic) NSView *veil; // the blur under the traffic lights
@property(nonatomic) CAGradientLayer *fade; // its mask

// approvals.m
@property(nonatomic) BOOL showSites; // the websites' list, not the apps'
@property(nonatomic, copy) NSString *selected; // the row picked for "−"; kept while a website just added is on its way
@property(nonatomic) BOOL revealSelected; // scroll to it once it is drawn
@property(nonatomic) NSButton *removeButton;
@property(nonatomic) BOOL addingSite; // a field to type a website in, under the websites
@property(nonatomic, copy) NSString *siteDraft;
@property(nonatomic) BOOL siteRefused; // the field's text cannot be added: its border is red until it changes
@property(nonatomic) NSTextField *siteField;
@property(nonatomic) BOOL managing; // the list shows check circles, to delete several at once
@property(nonatomic) NSMutableSet<NSString *> *checked;
@property(nonatomic) NSMutableArray<UCURow *> *approvalRows;
@property(nonatomic) NSButton *deleteButton, *checkAllButton;
@property(nonatomic) NSMutableArray<NSView *> *swapped; // what entering or leaving the mode fades: the choices, the circles
@property(nonatomic) NSMutableArray<NSLayoutConstraint *> *circleWidths;

- (void)rebuild;
- (NSView *)section:(NSView *)head accessory:(NSView *)accessory switcher:(NSView *)switcher
               groups:(NSArray<NSArray<NSView *> *> *)groups note:(NSString *)note;
@end

@interface UCUMainWindow (Approvals)
- (NSView *)approvalsSection;
- (void)toggleManage:(id)sender;
- (void)checkAll:(id)sender;
- (void)deleteChecked:(id)sender;
- (void)select:(UCURow *)row;
@end

#endif
