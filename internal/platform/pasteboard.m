// Clipboard use for foreground typing when an input method would compose key events:
// the text is pasted with ⌘V and the user's clipboard is put back afterwards, unless the
// user copied something in between. Our text is marked transient and concealed so
// clipboard managers skip it.
#import <AppKit/AppKit.h>
#import "bridge.h"
#import "util.h"

// The clipboard is ucu's from a put to the restore after it: another put waits for that
// restore, so the text of one paste is never saved as the user's clipboard for the next.
// What was saved is read and written only by whoever has the turn.
static dispatch_semaphore_t ucu_clipboard_turn(void) {
    static dispatch_semaphore_t turn;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ turn = dispatch_semaphore_create(1); });
    return turn;
}

static BOOL gHeld;
static NSArray<NSPasteboardItem *> *gSaved;
static NSInteger gOurChange = -1;

static BOOL ucu_clipboard_put_back(NSPasteboard *pb, NSArray<NSPasteboardItem *> *saved) {
    [pb clearContents];
    if (saved.count && ![pb writeObjects:saved]) return NO;
    NSArray<NSPasteboardItem *> *restored = pb.pasteboardItems;
    if (restored.count != saved.count) return NO;
    for (NSUInteger i = 0; i < saved.count; ++i) {
        for (NSPasteboardType type in saved[i].types) {
            if (![[restored[i] dataForType:type] isEqual:[saved[i] dataForType:type]]) return NO;
        }
    }
    return YES;
}

int ucu_clipboard_put(const char *text) {
    UCU_POOL;
    dispatch_semaphore_wait(ucu_clipboard_turn(), DISPATCH_TIME_FOREVER);
    NSPasteboard *pb = NSPasteboard.generalPasteboard;
    NSInteger change = pb.changeCount;
    NSArray *items = pb.pasteboardItems;
    NSMutableArray *saved = [NSMutableArray array];
    BOOL complete = items != nil || pb.types.count == 0;
    for (NSPasteboardItem *item in items) {
        if (!item.types.count) complete = NO;
        NSPasteboardItem *copy = [NSPasteboardItem new];
        for (NSPasteboardType type in item.types) {
            NSData *data = [item dataForType:type];
            if (!data || ![copy setData:data forType:type]) complete = NO;
        }
        [saved addObject:copy];
    }
    if (!complete || change != pb.changeCount) {
        dispatch_semaphore_signal(ucu_clipboard_turn());
        return 0;
    }
    [pb clearContents];
    NSPasteboardItem *ours = [NSPasteboardItem new];
    [ours setString:[NSString stringWithUTF8String:text] forType:NSPasteboardTypeString];
    [ours setData:[NSData data] forType:@"org.nspasteboard.TransientType"];
    [ours setData:[NSData data] forType:@"org.nspasteboard.ConcealedType"];
    if (![pb writeObjects:@[ours]]) { // the user's clipboard goes straight back
        BOOL restored = ucu_clipboard_put_back(pb, saved);
        dispatch_semaphore_signal(ucu_clipboard_turn());
        return restored ? 0 : -1;
    }
    gHeld = YES;
    gSaved = saved;
    gOurChange = pb.changeCount;
    return 1;
}

// Gives the turn back after a put that succeeded; without one there is nothing to restore.
int ucu_clipboard_restore(void) {
    UCU_POOL;
    if (!gHeld) return 0;
    NSPasteboard *pb = NSPasteboard.generalPasteboard;
    NSArray *saved = gSaved;
    BOOL ours = pb.changeCount == gOurChange;
    BOOL ok = !ours || ucu_clipboard_put_back(pb, saved);
    gHeld = NO;
    gSaved = nil;
    dispatch_semaphore_signal(ucu_clipboard_turn());
    return ok;
}
