// C interface between the Go engine and the Objective-C implementation, by file.
// Strings and buffers returned by these functions are malloc'd; the Go side frees them.
// Coordinates are global Quartz points (top-left origin of the primary display)
// unless a parameter name says otherwise. A function that acts returns 1 when it did and
// 0 when it did not, with the reason in *err when it takes one; one that returns a pid
// returns -1 for none. What the Objective-C files share among themselves is declared in
// the internal headers (ax_internal.h, overlay_internal.h, ui_internal.h, skylight.h, util.h).
#ifndef UCU_BRIDGE_H
#define UCU_BRIDGE_H

#include <stdint.h>

// app.m: the process, permissions, running and installed apps, windows, displays, launching.
void ucu_app_init(void);
void ucu_app_run(void);
void ucu_app_stop(void);
int ucu_ax_trusted(int prompt);
int ucu_screen_access(int request);
int ucu_listen_access(void);
void ucu_listen_request(void);
void ucu_ax_set_timeout(void);
char *ucu_apps_json(void);
char *ucu_app_json(int pid);
char *ucu_windows_json(int pid);
char *ucu_open_windows_json(void);
char *ucu_screens_json(void);
char *ucu_windows_at(double x, double y);
int ucu_frontmost_pid(void);
int ucu_is_desktop_shell(int pid);
int ucu_launched(int pid);
int ucu_chromium(int pid);
int ucu_screen_locked(void);
int ucu_display_asleep(void);
double ucu_user_idle_seconds(void);
int ucu_switch_input(void);
char *ucu_client_name(int pid);
char *ucu_process_chain(int pid);
char *ucu_app_info(const char *target);
char *ucu_app_names(const char *path);
char *ucu_url_handler(const char *url);
int ucu_app_self_activates(const char *target);
int ucu_launch_app(const char *target, char **err);
int ucu_launch_with(const char *path, const char *args_json, const char *env_json, char **err);
int ucu_open_url(const char *url, const char *target, char **err);

// quiet.m: apps never reached through accessibility.
void ucu_set_quiet_apps(const char *json);
int ucu_ax_quiet(int pid);

// capture.m: one window's picture, PNG encoded, plus optional JPEG transcoding.
unsigned char *ucu_capture_window(uint32_t wid, int width, int height, int *out_len, char **err);
unsigned char *ucu_encode_jpeg(const unsigned char *png, int len, int quality, int *out_len, char **err);

// ax_tree.m, ax.m, ax_window.m: accessibility snapshots with ids that stay stable while the
// element lives, the elements by id or at a point, and window management.
char *ucu_ax_snapshot(int pid, uint32_t wid, int max_nodes, int scope, int max_depth, char **err);
char *ucu_ax_info(int pid, uint32_t wid, int ident, char **err);
char *ucu_ax_hit(int pid, uint32_t wid, double x, double y, char **err);
int ucu_ax_hits(int pid, uint32_t wid, int ident, double x, double y, int above);
int ucu_ax_in_view(int pid, uint32_t wid, int ident);
char *ucu_ax_web_url(int pid, uint32_t wid, int ident);
char *ucu_ax_web_urls(int pid, uint32_t wid, int ident);
int ucu_ax_desktop_owner(int ident);
char *ucu_desktop_hit(double x, double y);
char *ucu_ax_focused(int pid, uint32_t wid);
int ucu_ax_composing(int pid);
int ucu_ax_foreign(int pid, uint32_t wid, int ident);
int ucu_ax_select_row(int pid, uint32_t wid, int ident, char **err);
int ucu_ax_foreign_cancel(int pid, uint32_t wid);
int ucu_ax_perform(int pid, uint32_t wid, int ident, const char *action, char **err);
int ucu_ax_hover(int pid, uint32_t wid, int ident, int *out_acted_id, char **err); // 1 acted, 0 unsupported, -1 error
int ucu_ax_unhover(int pid, uint32_t wid);
int ucu_ax_set_value(int pid, uint32_t wid, int ident, const char *value, char **err);
int ucu_ax_focus(int pid, uint32_t wid, int ident, char **err);
int ucu_ax_unfocus(int pid, uint32_t wid, int ident);
int ucu_ax_element_focused(int pid, uint32_t wid, int ident); // 1 focused, 0 unfocused, -1 unknown
int ucu_ax_select_whole_text(int pid, uint32_t wid, int ident, int *out_len);
int ucu_ax_collapse_caret(int pid, uint32_t wid, int ident);
int ucu_ax_text_selection(int pid, uint32_t wid, int ident, int *out_loc, int *out_len);
int ucu_ax_drop_completion(int pid, uint32_t wid, int ident, const char *text); // 1 when there was one
int ucu_ax_insert_text(int pid, uint32_t wid, int ident, const char *text, char **err);
int ucu_ax_splice_value(int pid, uint32_t wid, int ident, const char *text, char **err);
void ucu_ax_forget(int pid, uint32_t wid);
char *ucu_ax_window_document(int pid, uint32_t wid);
int ucu_ax_window_edited(int pid, uint32_t wid); // 1 edited, 0 clean, -1 unknown
int ucu_ax_window_has_document_ui(int pid, uint32_t wid); // 1 document window, 0 not
int ucu_ax_is_doc_actions_desc(const char *desc);
int ucu_ax_is_edited_status_title(const char *title);
int ucu_ax_window_present(int pid, uint32_t wid);
int ucu_ax_inside(int pid, uint32_t wid, int inner, int outer);
char *ucu_ax_row_words(int pid, uint32_t wid, int ident); // a JSON array, NULL outside a row
int ucu_ax_suggestion_of(int pid, uint32_t wid, int at, int field); // 1 yes, 0 no, -1 in a list not tied to the field
uint32_t ucu_ax_focused_window(int pid);
uint32_t ucu_ax_sheet(int pid, uint32_t wid); // the sheet on a window, or 0
int ucu_ax_stands_alone(int pid, uint32_t wid); // whether a window is a document's, not a dialog or panel
int ucu_belongs_to(int pid, uint32_t wid, uint32_t other); // whether a window is wid or hangs on it
int ucu_ax_is_list(int pid, uint32_t wid); // a window that is nothing but a list
uint32_t ucu_ax_popup_host(int pid, uint32_t wid); // host main window id for an unowned popup window, or 0
int ucu_window_rect_covered(int pid, uint32_t wid, double x, double y, double w, double h);
int ucu_ax_popup_shows(int pid, uint32_t wid, int ident, const char *value);
int ucu_ax_popup_focused(int pid, uint32_t wid, int ident);
int ucu_ax_popup_menu_open(int pid, uint32_t wid, int ident);
char *ucu_app_onscreen_windows_json(int pid);
int ucu_ascii_keycode(uint16_t ch);
uint32_t ucu_ax_keys_to(int pid, uint32_t wid, int change); // the other window that takes the keys, or 0
int ucu_ax_window(int pid, uint32_t wid, const char *action, double x, double y, double w, double h, char **err);
int ucu_ax_window_minimized(int pid, uint32_t wid);

// ax_menu.m: menu bar commands. ucu_ax_menu returns -1 for an item that is disabled.
int ucu_ax_menu(int pid, const char *path_json, char **err);
char *ucu_ax_menus(int pid, const char *path_json, char **err);
int ucu_ax_close_menus(int pid);

// desktop.m: menu bar status items, Dock, front app menus; display capture.
char *ucu_desktop_snapshot(char **err);
unsigned char *ucu_capture_display(int index, int width, int height, int *out_len, char **err);

// ocr.m: text recognition on a PNG, boxes in its pixels.
char *ucu_ocr_png(const unsigned char *png, int len, char **err);
void ucu_ocr_warm(void);

// annotate.m: element boxes and ids drawn on a PNG.
unsigned char *ucu_annotate_png(const unsigned char *png, int len, const char *boxes_json, int *out_len);

// input.m: events routed to one process; never posted to the global HID tap.
int ucu_skylight_available(void);
int ucu_mouse_click(int pid, uint32_t wid, double x, double y, double wx, double wy,
                    int button, int count, int primer, int key, uintptr_t guard, char **err);
int ucu_scroll(int pid, uint32_t wid, double x, double y, double wx, double wy,
               int dx, int dy, uintptr_t guard, char **err);
int ucu_mouse_path(int pid, uint32_t wid, const double *xs, const double *ys, const double *ts, int n,
                   double up, double win_x, double win_y, int button, uint64_t flags, int primer, int key, uintptr_t guard, char **err);
void ucu_sleep_until(uint64_t t0, double at);
int ucu_prepare_key(int pid);
void ucu_key_event(int pid, int keycode, uint64_t flags, int down, uint16_t types);
void ucu_unicode_event(int pid, const uint16_t *chars, int len);
void ucu_key_touch(uint32_t wid);
void ucu_key_window(int pid, uint32_t wid);
void ucu_key_release_all(void);
void ucu_key_release_pid(int pid);

// foreground.m: explicit foreground fallback with real HID events.
int ucu_activate(int pid, uint32_t wid, char **err);
int ucu_keyboard_pid(void);
int ucu_same_app(int pid, int other);
int ucu_keys_pid(int pid, uint32_t *panel); // the app, or the service showing the panel its focus is in
int ucu_has_keyboard(int pid);
int ucu_window_told_covered(uint32_t wid, int tell);
char *ucu_desktop_screens_json(void);
int ucu_keys_go_to(int pid);
void ucu_keys_only_to(int pid);
void ucu_keys_to_any(void);
int ucu_keys_kept(void);
void ucu_key_forget(int pid);
void ucu_mouse_location(double *x, double *y);
void ucu_mouse_warp(double x, double y);
void ucu_hid_move(double x, double y);
int ucu_window_of(int pid, uint32_t wid);
int ucu_window_frame(int pid, uint32_t wid, double *x, double *y, double *w, double *h);
int ucu_interrupted(void);
int ucu_secure_entry(void);
void ucu_place_pointer(double x, double y);
int ucu_before_send(uintptr_t guard, int step);
void ucu_hid_click(double x, double y, int button, int nth);
void ucu_hid_scroll(int dx, int dy, uintptr_t guard);
void ucu_hid_path(const double *xs, const double *ys, const double *ts, int n, double up, int button, uint64_t flags, uintptr_t guard);
void ucu_hid_combo(int keycode, uint64_t flags, uint16_t types);
uint64_t ucu_modifiers_held(void);
void ucu_release_modifiers(void);

// pasteboard.m: clipboard for foreground pasting, restored afterwards.
int ucu_clipboard_put(const char *text);
int ucu_clipboard_restore(void);

// keymap.m: characters producible on the current keyboard layout.
char *ucu_keymap_json(void);
int ucu_input_method_enabled(void);

// sysdialog.m: the dialogs macOS itself shows, and the keychain. ucu_keychain_get returns
// 1 with *out set, 0 when there is no such item, -1 when it cannot be read.
char *ucu_system_dialogs(const char *owners_json);
char *ucu_system_dialog_shots(uint32_t window);
int ucu_system_dialog_press(int pid, uint32_t window, const char *title);
int ucu_system_dialog_fill(int pid, uint32_t window, const char *secret);
uintptr_t ucu_watch_dialog_input_start(int pid, uint32_t wid);
int ucu_watch_dialog_input_touched(uintptr_t handle);
void ucu_watch_dialog_input_stop(uintptr_t handle);
int ucu_keychain_get(const char *service, char **out);
int ucu_keychain_set(const char *service, const char *value);
int ucu_keychain_delete(const char *service);

// overlay.m: the agent cursor, drawn on every display.
void ucu_overlay_start(void);
int ucu_overlay_move(const char *session, double x, double y, int timeout_ms, uint32_t wid);
void ucu_overlay_click(const char *session);
void ucu_overlay_press(const char *session, const double *xs, const double *ys, const double *ts, int n, double up);
void ucu_overlay_fail(const char *session);
void ucu_overlay_end(const char *session);
// The color a session's cursor fog shows (assigned on first use, like the cursor's).
void ucu_overlay_color(const char *session, double *hue, double *saturation);

// status.m, window.m, panel.m: the menu bar item and pause shortcut, the window, the
// prompt banners.
void ucu_status_update(const char *state_json);
void ucu_hotkey_set(const char *spec);
void ucu_main_window_show(int auto_request);
int ucu_prompt(const char *spec_json, double timeout);
void ucu_prompt_dismiss(const char *token);

#endif
