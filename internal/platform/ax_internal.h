// Accessibility internals shared by the ax*.m files and the files that reach windows and
// elements through them (desktop.m, foreground.m, input.m, sysdialog.m).
#ifndef UCU_AX_INTERNAL_H
#define UCU_AX_INTERNAL_H

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>

// Private: the window an element belongs to.
extern AXError _AXUIElementGetWindow(AXUIElementRef element, CGWindowID *identifier);

// ax_registry.m: element registries, the per-app lock, and each process's web accessibility.

// The last id given out in an app. Its windows share one, so that an id from a sheet names no
// other element in the window behind it.
@interface UCUIdCounter : NSObject
@property(nonatomic) int last;
@end

// Elements handed out for one window. Ids survive across snapshots while the
// underlying element is alive, so an agent's earlier ids keep pointing at the same control.
@interface UCURegistry : NSObject
@property(nonatomic, strong) UCUIdCounter *counter;
@property(nonatomic, strong) NSMutableDictionary<NSNumber *, id> *elements;  // id -> AXUIElementRef
@property(nonatomic, strong) NSMutableDictionary<NSNumber *, NSNumber *> *web; // id -> inside web content
@property(nonatomic, strong) id hoveredElement;                              // AXUIElementRef expanded via AXShowAlternateUI
- (int)idForElement:(AXUIElementRef)el web:(BOOL)web;
- (AXUIElementRef)elementForId:(int)ident;
// Replaces the element set with a fresh walk while keeping ids of surviving elements.
- (void)beginSnapshot;
- (void)endSnapshot;
@end

id ucu_ax_lock(int pid); // guards the registries of one app (0: the desktop)
UCURegistry *ucu_registry(int pid, uint32_t wid);
UCURegistry *ucu_registry_existing(int pid, uint32_t wid);
uint32_t ucu_registry_window(int pid, int ident); // the window of the app that gave this id, or 0
void ucu_registry_drop(int pid, uint32_t wid);
BOOL ucu_enable_web_accessibility(int pid, AXUIElementRef app); // YES when newly enabled
double ucu_web_warmup_age(int pid); // seconds since web accessibility was enabled, -1 if never
BOOL ucu_web_settled(int pid, BOOL settle); // a process whose empty groups were already waited for

// ax_menu.m: chooses an item of a pop-up button by its title; 0 with *err, the menu closed.
int ucu_choose_item(AXUIElementRef popup, NSString *title, char **err);

// ax_window.m: the element of a window, also on another Space or shown inside another window.
AXUIElementRef ucu_window_element(AXUIElementRef app, uint32_t wid); // +1 retained or NULL
AXUIElementRef ucu_window_element_own(AXUIElementRef app, uint32_t wid); // the same, without searching other Spaces
uint32_t ucu_parent_window(uint32_t wid); // the window it is attached to, or 0
BOOL ucu_normal_window(uint32_t wid);
uint32_t ucu_hosted_window(int pid, uint32_t host, CGPoint *offset); // the hidden window a frame shows, or 0
uint32_t ucu_hosted_window_in(NSArray *list, int pid, uint32_t host, CGPoint *offset); // the same, in a window list read already
uint32_t ucu_window_id_of(AXUIElementRef el);
uint32_t ucu_input_window(int pid, uint32_t wid, CGPoint *local); // the window that takes input for wid

// ax_attr.m: attributes, read and turned into what agents see.
id ucu_attr(AXUIElementRef el, CFStringRef name);
NSString *ucu_nonempty(id v); // a string with something in it, or nil
CGRect ucu_rect(id position, id size); // from AXValues; CGRectNull when either is missing
CGRect ucu_frame(AXUIElementRef el);
NSArray<NSString *> *ucu_actions(AXUIElementRef el);
// The name an agent sees for an action: "AX" dropped, and for an app-defined action
// (reported as "Name:Copy\nTarget:0x0\nSelector:(null)") only its name.
NSString *ucu_action_label(NSString *raw);
NSString *ucu_label(AXUIElementRef el, NSString *role);
id ucu_value_json(id value, NSString *role, NSString *subrole);
BOOL ucu_is_text_input(NSString *role, NSString *subrole);
BOOL ucu_is_rich_editor(AXUIElementRef el, NSString *role);
// An element as agents get it, in the one form snapshots and single elements share: id,
// role and frame, then subrole, label, value, actions (by their labels, scrolling into
// view left out), web, text input and rich editor where there are. Callers add the rest.
NSMutableDictionary *ucu_node_json(AXUIElementRef el, int ident, NSString *role, NSString *subrole,
                                   NSString *label, id value, CGRect frame, NSArray<NSString *> *actions, BOOL web);
NSDictionary *ucu_element_json(AXUIElementRef el, int ident, BOOL web); // read here, with its focus and window

// app.m: whether a running app is built on Chromium (Electron too), whose web content
// has an accessibility tree only once asked for, and window server metadata helpers.
BOOL ucu_app_is_chromium(int pid);
NSDictionary *ucu_window_info(uint32_t wid);
int ucu_window_rect_covered(int pid, uint32_t wid, double x, double y, double w, double h);

// ax_window.m: resolves an unowned popup window id (menu/popover) to its host main window id.
uint32_t ucu_popup_host_window(int pid, uint32_t wid, AXUIElementRef *out_popup);

// ax_menu.m: helpers for silent type-ahead selection on covered native pop-up buttons.
int ucu_popup_shows_item(AXUIElementRef popup, NSString *title);
int ucu_popup_is_focused(int pid, uint32_t wid, AXUIElementRef popup);
int ucu_popup_menu_open(int pid, AXUIElementRef popup);

#endif
