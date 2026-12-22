#import <Cocoa/Cocoa.h>

static NSImage *load(const void *data, size_t len) {
	NSImage *img = [[NSImage alloc] initWithData:[NSData dataWithBytes:data length:len]];
	return img.valid ? img : nil;
}

int svgSize(const void *data, size_t len, double *w, double *h) {
	@autoreleasepool {
		NSImage *img = load(data, len);
		*w = img.size.width;
		*h = img.size.height;
		return img != nil;
	}
}

// svgDraw fills pix, which holds w by h pixels of premultiplied RGBA.
int svgDraw(const void *data, size_t len, unsigned char *pix, int w, int h) {
	@autoreleasepool {
		NSImage *img = load(data, len);
		CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
		CGContextRef ctx = CGBitmapContextCreate(pix, w, h, 8, w * 4, space, (uint32_t)kCGImageAlphaPremultipliedLast);
		CGColorSpaceRelease(space);
		if (img == nil || ctx == NULL) {
			CGContextRelease(ctx);
			return 0;
		}
		NSGraphicsContext *old = NSGraphicsContext.currentContext;
		NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:NO];
		[img drawInRect:NSMakeRect(0, 0, w, h)];
		NSGraphicsContext.currentContext = old;
		CGContextRelease(ctx);
		return 1;
	}
}
