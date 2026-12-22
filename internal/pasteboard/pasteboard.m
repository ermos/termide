#import <Cocoa/Cocoa.h>

static NSArray<NSURL *> *imageFiles(NSPasteboard *board) {
	NSArray *all = [board readObjectsForClasses:@[ NSURL.class ] options:@{NSPasteboardURLReadingFileURLsOnlyKey : @YES}];
	NSArray *images = [board readObjectsForClasses:@[ NSURL.class ]
		options:@{NSPasteboardURLReadingFileURLsOnlyKey : @YES, NSPasteboardURLReadingContentsConformToTypesKey : NSImage.imageTypes}];
	return images.count == all.count ? images : @[];
}

// pasteFiles returns the paths of the copied files, one per line, or NULL if
// they are not all images. The caller frees it.
char *pasteFiles(void) {
	@autoreleasepool {
		NSArray<NSURL *> *files = imageFiles(NSPasteboard.generalPasteboard);
		return files.count > 0 ? strdup([[files valueForKey:@"path"] componentsJoinedByString:@"\n"].UTF8String) : NULL;
	}
}

// pasteHasImage tells whether there is an image without a text, since a
// spreadsheet or a word processor offers a picture of the text it copies. A
// copied file comes with its icon.
int pasteHasImage(void) {
	@autoreleasepool {
		NSPasteboard *board = NSPasteboard.generalPasteboard;
		return [board availableTypeFromArray:@[ NSPasteboardTypeString, NSPasteboardTypeFileURL ]] == nil &&
			[board availableTypeFromArray:@[ NSPasteboardTypePNG, NSPasteboardTypeTIFF ]] != nil;
	}
}

// pasteImage returns the image as a PNG, or NULL. The caller frees it.
void *pasteImage(size_t *len) {
	@autoreleasepool {
		NSPasteboard *board = NSPasteboard.generalPasteboard;
		NSData *png = [board dataForType:NSPasteboardTypePNG];
		if (png == nil) {
			NSData *tiff = [board dataForType:NSPasteboardTypeTIFF];
			png = tiff ? [[NSBitmapImageRep imageRepWithData:tiff] representationUsingType:NSBitmapImageFileTypePNG properties:@{}] : nil;
		}
		if (png.length == 0) {
			return NULL;
		}
		void *out = malloc(png.length);
		if (out != NULL) {
			memcpy(out, png.bytes, png.length);
			*len = png.length;
		}
		return out;
	}
}
