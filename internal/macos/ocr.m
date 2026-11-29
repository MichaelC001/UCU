// Text recognition on a window screenshot, for apps that draw their own UI and expose
// little through accessibility. Coordinates come back in screenshot pixels.
#import <AppKit/AppKit.h>
#import <Vision/Vision.h>
#import "bridge.h"
#import "util.h"

char *ucu_ocr_png(const unsigned char *png, int len, char **err) {
    UCU_POOL;
    CGImageRef image = ucu_png_image(png, len);
    if (!image) { ucu_set_err(err, @"could not decode the screenshot"); return NULL; }
    size_t w = CGImageGetWidth(image), h = CGImageGetHeight(image);

    VNRecognizeTextRequest *req = [[VNRecognizeTextRequest alloc] init];
    req.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
    req.recognitionLanguages = @[@"zh-Hans", @"zh-Hant", @"en-US"];
    req.usesLanguageCorrection = YES;
    VNImageRequestHandler *handler = [[VNImageRequestHandler alloc] initWithCGImage:image options:@{}];
    NSError *error = nil;
    BOOL ok = [handler performRequests:@[req] error:&error];
    CGImageRelease(image);
    if (!ok) { ucu_set_err(err, error.localizedDescription ?: @"text recognition failed"); return NULL; }

    NSMutableArray *out = [NSMutableArray array];
    for (VNRecognizedTextObservation *obs in req.results) {
        VNRecognizedText *best = [obs topCandidates:1].firstObject;
        if (!best || best.confidence < 0.3) continue;
        CGRect b = obs.boundingBox; // normalized, bottom-left origin
        [out addObject:@{
            @"text": best.string,
            @"x": @((int)round(b.origin.x * w)),
            @"y": @((int)round((1 - b.origin.y - b.size.height) * h)),
            @"w": @((int)round(b.size.width * w)),
            @"h": @((int)round(b.size.height * h)),
        }];
    }
    return ucu_json(out);
}

// Recognizes a line drawn here once, so the models are loaded before a dialog has to be
// read: the first recognition of a new build of UCU takes about a minute (measured on
// macOS 27.2), later ones well under a second.
void ucu_ocr_warm(void) {
    UCU_POOL;
    NSImage *img = [NSImage imageWithSize:NSMakeSize(240, 48) flipped:NO drawingHandler:^BOOL(NSRect r) {
        [NSColor.whiteColor setFill];
        NSRectFill(r);
        [@"UCU 文字识别" drawAtPoint:NSMakePoint(8, 12) withAttributes:@{NSFontAttributeName: [NSFont systemFontOfSize:20]}];
        return YES;
    }];
    CGImageRef image = [img CGImageForProposedRect:NULL context:nil hints:nil];
    if (!image) return;
    VNRecognizeTextRequest *req = [[VNRecognizeTextRequest alloc] init];
    req.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
    req.recognitionLanguages = @[@"zh-Hans", @"zh-Hant", @"en-US"];
    req.usesLanguageCorrection = YES;
    [[[VNImageRequestHandler alloc] initWithCGImage:image options:@{}] performRequests:@[req] error:nil];
}
