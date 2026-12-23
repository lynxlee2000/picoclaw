#import <UIKit/UIKit.h>

// The dock's fixed-position outlines remain visible outside this aperture.
// Inside it the selected artwork is sampled through a curved glass edge.
@interface PicoLensArtwork : UIView
- (instancetype)initWithFrame:(CGRect)frame icons:(NSArray<UIButton *> *)buttons;
- (void)renderAt:(CGFloat)x step:(CGFloat)step scale:(CGSize)scale lift:(CGFloat)lift dark:(BOOL)dark;
@end
