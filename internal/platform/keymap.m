// Characters the current keyboard layout can type, with the key code and modifiers for each.
// Key codes are physical positions, so a fixed US table would type the wrong characters on
// other layouts. When an input method (e.g. Pinyin) is active, the layout underneath it is used.
#import <Carbon/Carbon.h>
#import <AppKit/AppKit.h>
#import "bridge.h"
#import "util.h"

static char *ucu_keymap_json_main(void) {
    TISInputSourceRef src = TISCopyCurrentKeyboardLayoutInputSource();
    CFDataRef data = src ? TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData) : NULL;
    if (!data) {
        if (src) CFRelease(src);
        src = TISCopyCurrentASCIICapableKeyboardLayoutInputSource();
        data = src ? TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData) : NULL;
    }
    NSMutableDictionary *map = [NSMutableDictionary dictionary];
    if (!data) {
        if (src) CFRelease(src);
        return ucu_json(map);
    }
    const UCKeyboardLayout *layout = (const UCKeyboardLayout *)CFDataGetBytePtr(data);
    const UInt32 mods[] = {0, shiftKey >> 8, optionKey >> 8, (shiftKey | optionKey) >> 8};
    const uint64_t flags[] = {0, kCGEventFlagMaskShift, kCGEventFlagMaskAlternate,
                              kCGEventFlagMaskShift | kCGEventFlagMaskAlternate};
    for (int m = 0; m < 4; m++) {
        for (UInt16 kc = 0; kc < 128; kc++) {
            UInt32 dead = 0;
            UniChar chars[4];
            UniCharCount len = 0;
            OSStatus s = UCKeyTranslate(layout, kc, kUCKeyActionDown, mods[m], LMGetKbdType(),
                                        kUCKeyTranslateNoDeadKeysBit, &dead, 4, &len, chars);
            if (s != noErr || len != 1 || chars[0] < 0x20 || chars[0] == 0x7F) continue;
            NSString *key = [NSString stringWithCharacters:chars length:1];
            if (!map[key]) map[key] = @[@(kc), @(flags[m])];
        }
    }
    CFRelease(src);
    return ucu_json(map);
}

// Whether any input method (Pinyin, Kana, …) is enabled. Letters typed as key events
// would be composed by it, and with per-document input sources the target app's
// context may use it even when the user's current app does not.
static int ucu_input_method_enabled_main(void) {
    NSDictionary *filter = @{
        (__bridge NSString *)kTISPropertyInputSourceCategory: (__bridge NSString *)kTISCategoryKeyboardInputSource,
        (__bridge NSString *)kTISPropertyInputSourceIsEnabled: @YES,
    };
    CFArrayRef list = TISCreateInputSourceList((__bridge CFDictionaryRef)filter, false);
    int found = 0;
    for (CFIndex i = 0; list && i < CFArrayGetCount(list) && !found; i++) {
        TISInputSourceRef s = (TISInputSourceRef)CFArrayGetValueAtIndex(list, i);
        CFStringRef type = TISGetInputSourceProperty(s, kTISPropertyInputSourceType);
        found = type && (CFEqual(type, kTISTypeKeyboardInputMode) || CFEqual(type, kTISTypeKeyboardInputMethodWithoutModes) ||
                         CFEqual(type, kTISTypeKeyboardInputMethodModeEnabled));
    }
    if (list) CFRelease(list);
    return found;
}

char *ucu_keymap_json(void) {
    __block char *out = NULL;
    ucu_main_sync(^{ out = ucu_keymap_json_main(); });
    return out;
}

int ucu_input_method_enabled(void) {
    __block int out = 0;
    ucu_main_sync(^{ out = ucu_input_method_enabled_main(); });
    return out;
}
