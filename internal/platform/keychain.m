// The keychain items behind "always allow" for system dialogs.
#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import "bridge.h"
#import "util.h"

// Nothing here shows a prompt: one that nobody is there to answer would hold up the
// daemon. An item is readable only by the program that stored it, so another build gets
// a refusal instead, and the dialog is simply asked about.

static NSDictionary *ucu_kc_query(const char *service) {
    return @{(id)kSecClass: (id)kSecClassGenericPassword, (id)kSecAttrService: @(service), (id)kSecAttrAccount: @"ucu"};
}

// Returns 1 with *out set, 0 when there is no such item, -1 when it cannot be read.
int ucu_keychain_get(const char *service, char **out) {
    UCU_POOL;
    SecKeychainSetUserInteractionAllowed(false);
    NSMutableDictionary *q = [ucu_kc_query(service) mutableCopy];
    q[(id)kSecReturnData] = @YES;
    CFTypeRef data = NULL;
    OSStatus st = SecItemCopyMatching((__bridge CFDictionaryRef)q, &data);
    SecKeychainSetUserInteractionAllowed(true);
    if (st == errSecItemNotFound) return 0;
    if (st != errSecSuccess || !data) return -1;
    NSData *d = CFBridgingRelease(data);
    *out = ucu_cstr([[NSString alloc] initWithData:d encoding:NSUTF8StringEncoding] ?: @"");
    return 1;
}

// Changes the item in place, or adds it when there is none: what was stored stays until
// the new value is.
int ucu_keychain_set(const char *service, const char *value) {
    UCU_POOL;
    NSDictionary *q = ucu_kc_query(service);
    NSData *data = [@(value) dataUsingEncoding:NSUTF8StringEncoding];
    SecKeychainSetUserInteractionAllowed(false);
    OSStatus st = SecItemUpdate((__bridge CFDictionaryRef)q, (__bridge CFDictionaryRef)@{(id)kSecValueData: data});
    if (st == errSecItemNotFound) {
        NSMutableDictionary *add = [q mutableCopy];
        add[(id)kSecValueData] = data;
        st = SecItemAdd((__bridge CFDictionaryRef)add, NULL);
    }
    SecKeychainSetUserInteractionAllowed(true);
    return st == errSecSuccess;
}

// Returns 1 when the item is gone, whether or not there was one.
int ucu_keychain_delete(const char *service) {
    UCU_POOL;
    SecKeychainSetUserInteractionAllowed(false);
    OSStatus st = SecItemDelete((__bridge CFDictionaryRef)ucu_kc_query(service));
    SecKeychainSetUserInteractionAllowed(true);
    return st == errSecSuccess || st == errSecItemNotFound;
}
