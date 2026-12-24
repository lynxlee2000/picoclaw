#import <UIKit/UIKit.h>

extern void picoKeyboardEdge(float inset);

// MyGo paints the editor in Metal. Give UIKit a real layout constraint and
// forward the presented edge, including interrupted keyboard transitions.
@interface PicoKeyboardGuide : UIView
@property(nonatomic, strong) CADisplayLink *link;
@property(nonatomic) CGFloat lastInset;
@end

@implementation PicoKeyboardGuide
- (void)stop {
    [self.link invalidate];
    self.link = nil;
}

- (void)didMoveToWindow {
    [super didMoveToWindow];
    if (!self.window) {
        [self stop];
        self.lastInset = 0;
    } else {
        [self setNeedsLayout];
    }
}

- (void)layoutSubviews {
    [super layoutSubviews];
    if (!self.window || self.link) return;
    // Sample after the layout transaction commits. UIKit may have already
    // assigned the final bounds while the presentation layer is still moving.
    self.link = [CADisplayLink displayLinkWithTarget:self selector:@selector(sample:)];
    float fps = self.window.screen.maximumFramesPerSecond;
    self.link.preferredFrameRateRange = CAFrameRateRangeMake(MIN(60, fps), fps, fps);
    [self.link addToRunLoop:NSRunLoop.mainRunLoop forMode:NSRunLoopCommonModes];
}

- (void)sample:(CADisplayLink *)link {
    CALayer *shown = self.layer.presentationLayer ?: self.layer;
    CGFloat inset = CGRectGetHeight(shown.bounds);
    BOOL settled = fabs(inset - self.bounds.size.height) < 0.25;
    if (settled) inset = self.bounds.size.height;
    if (inset != self.lastInset) {
        self.lastInset = inset;
        picoKeyboardEdge(inset);
    }
    if (settled) [self stop];
}
@end

void picoInstallKeyboardGuide(UIView *host) {
    PicoKeyboardGuide *guide = [[PicoKeyboardGuide alloc] initWithFrame:CGRectZero];
    guide.translatesAutoresizingMaskIntoConstraints = NO;
    guide.userInteractionEnabled = NO;
    guide.accessibilityElementsHidden = YES;
    [host addSubview:guide];
    NSLayoutConstraint *keyboard = [guide.topAnchor constraintEqualToAnchor:host.keyboardLayoutGuide.topAnchor];
    keyboard.priority = UILayoutPriorityRequired - 1;
    // Reserve the 46pt floating tab strip, its 2pt bottom inset and clearance.
    [NSLayoutConstraint activateConstraints:@[
        [guide.leadingAnchor constraintEqualToAnchor:host.leadingAnchor],
        [guide.widthAnchor constraintEqualToConstant:1],
        [guide.bottomAnchor constraintEqualToAnchor:host.bottomAnchor],
        [guide.topAnchor constraintLessThanOrEqualToAnchor:host.safeAreaLayoutGuide.bottomAnchor constant:-50],
        keyboard,
    ]];
#if !__has_feature(objc_arc)
    [guide release];
#endif
}
