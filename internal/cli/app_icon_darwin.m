#import <Cocoa/Cocoa.h>

// Use the containing application for a helper executable inside a bundle.
// For a bare process name prefer the bundle actually running on this Mac.
static NSString *pr_bundle_path(NSString *process) {
    if (process.isAbsolutePath) {
        NSRange part = [process rangeOfString:@".app/" options:NSCaseInsensitiveSearch];
        if (part.location != NSNotFound)
            return [process substringToIndex:NSMaxRange(part)-1];
        return [process.pathExtension.lowercaseString isEqualToString:@"app"] ? process : nil;
    }
    for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
        if ([app.executableURL.lastPathComponent isEqualToString:process] && app.bundleURL)
            return app.bundleURL.path;
    }
    NSString *name = [process.pathExtension.lowercaseString isEqualToString:@"app"]
        ? process : [process stringByAppendingPathExtension:@"app"];
    for (NSString *dir in @[@"~/Applications", @"/Applications", @"/System/Applications",
                            @"/Applications/Utilities", @"/System/Applications/Utilities"]) {
        NSString *path = [dir.stringByExpandingTildeInPath stringByAppendingPathComponent:name];
        if ([NSFileManager.defaultManager fileExistsAtPath:path])
            return path;
    }
    return nil;
}

// NSWorkspace supports icon lookup from a background thread. Draw a private
// copy to a bitmap of a known size, regardless of the bundle's icon format.
void *pr_app_icon(const char *process, int *length) {
    @autoreleasepool {
        NSString *path = pr_bundle_path([NSString stringWithUTF8String:process]);
        if (!path || ![NSFileManager.defaultManager fileExistsAtPath:path])
            return NULL;
        NSImage *icon = [NSWorkspace.sharedWorkspace iconForFile:path];
        if (!icon)
            return NULL;
        NSBitmapImageRep *bitmap = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL
            pixelsWide:96 pixelsHigh:96 bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES
            isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
        if (!bitmap)
            return NULL;
        [NSGraphicsContext saveGraphicsState];
        [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:bitmap]];
        [icon drawInRect:NSMakeRect(0,0,96,96) fromRect:NSZeroRect operation:NSCompositingOperationCopy fraction:1];
        [NSGraphicsContext restoreGraphicsState];
        NSData *png = [bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
#if !__has_feature(objc_arc)
        [bitmap release];
#endif
        if (!png.length)
            return NULL;
        void *bytes = malloc(png.length);
        if (bytes) {
            memcpy(bytes, png.bytes, png.length);
            *length = (int)png.length;
        }
        return bytes;
    }
}

// Enumerate bundles without launching them. Use the outer bundle as the
// routing boundary so network helpers inside it follow the same route.
static void pr_add_bundle(NSMutableDictionary *apps, NSURL *url) {
    if (!url || ![url.pathExtension.lowercaseString isEqualToString:@"app"])
        return;
    NSURL *bundle = url.URLByResolvingSymlinksInPath;
    NSString *path = bundle.path;
    if (!path || apps[path] || ![bundle.pathExtension.lowercaseString isEqualToString:@"app"])
        return;
    NSString *name = [[NSFileManager defaultManager] displayNameAtPath:path];
    if ([name.pathExtension.lowercaseString isEqualToString:@"app"])
        name = name.stringByDeletingPathExtension;
    if (name.length)
        apps[path] = @{@"name":name, @"process":[path stringByAppendingString:@"/"]};
}

char *pr_installed_apps(void) {
    @autoreleasepool {
        NSMutableDictionary *apps = [NSMutableDictionary dictionary];
        NSFileManager *manager = NSFileManager.defaultManager;
        for (NSString *dir in @[@"~/Applications", @"/Applications", @"/System/Applications",
                                @"/System/Library/CoreServices/Applications"]) {
            NSURL *root = [NSURL fileURLWithPath:dir.stringByExpandingTildeInPath isDirectory:YES];
            NSDirectoryEnumerator *files = [manager enumeratorAtURL:root
                includingPropertiesForKeys:@[NSURLIsPackageKey]
                options:NSDirectoryEnumerationSkipsHiddenFiles | NSDirectoryEnumerationSkipsPackageDescendants
                errorHandler:nil];
            for (NSURL *url in files)
                pr_add_bundle(apps, url);
        }
        // Include running apps installed outside the standard folders.
        for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
            if (app.activationPolicy == NSApplicationActivationPolicyRegular)
                pr_add_bundle(apps, app.bundleURL);
        }
        NSData *data = [NSJSONSerialization dataWithJSONObject:apps.allValues options:0 error:NULL];
        if (!data) return NULL;
        return strndup(data.bytes, data.length);
    }
}
