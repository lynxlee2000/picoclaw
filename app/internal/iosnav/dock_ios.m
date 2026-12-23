#import <UIKit/UIKit.h>
#import <objc/runtime.h>
#import "lens_ios.h"

// The controller still owns navigation. Only the moving selection has a
// material: there is no background view spanning the three destinations.
@interface PicoTabStrip : UIView
@property(nonatomic, assign) UITabBarController *tabs;
@property(nonatomic, strong) UIView *lens;
@property(nonatomic, strong) UIStackView *buttons;
@property(nonatomic) NSInteger current;
@property(nonatomic, strong) CADisplayLink *clock;
@property(nonatomic) CFTimeInterval lastTime;
@property(nonatomic) CGFloat positionX, targetX, velocity, lift, liftVelocity;
@property(nonatomic) BOOL trackingFinger, dragging;
@property(nonatomic) CGFloat flow;
@property(nonatomic) NSInteger preview;
@property(nonatomic, strong) CAGradientLayer *rim;
@property(nonatomic, strong) PicoLensArtwork *artwork;
@property(nonatomic, strong) CAShapeLayer *aperture;
@property(nonatomic, strong) CAGradientLayer *glint;
@property(nonatomic, strong) CAGradientLayer *reflection;
@property(nonatomic) CGPoint contact;
@property(nonatomic) CGFloat flash;
@property(nonatomic, strong) UISelectionFeedbackGenerator *feedback;
- (void)selectIndex:(NSInteger)index animated:(BOOL)animated;
@end

// A broad reflection near the rim and a weaker one on the opposite
// edge. These stay below the glyphs and share the lens's rounded clip.
static CAGradientLayer *reflectionLayer(UIView *lens) {
    CAGradientLayer *light = [CAGradientLayer layer];
    light.type = kCAGradientLayerRadial;
    light.frame = lens.bounds;
    light.colors = @[(id)UIColor.whiteColor.CGColor,
                     (id)[UIColor.whiteColor colorWithAlphaComponent:.35].CGColor,
                     (id)[UIColor.whiteColor colorWithAlphaComponent:0].CGColor];
    light.locations = @[@0, @.39, @1];
    [lens.layer addSublayer:light];
    return light;
}

@implementation PicoTabStrip
- (instancetype)initWithTabs:(UITabBarController *)tabs {
    if (!(self = [super initWithFrame:CGRectMake(0, 0, 258, 46)])) return nil;
    self.tabs = tabs;
    self.current = tabs.selectedIndex;
    UIVisualEffect *effect;
    if (@available(iOS 26.0, *)) {
        UIGlassEffect *glass = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
        glass.interactive = YES;
        effect = glass;
    } else {
        effect = [UIBlurEffect effectWithStyle:UIBlurEffectStyleSystemMaterial];
    }
    self.lens = [[UIVisualEffectView alloc] initWithEffect:effect];
    self.lens.userInteractionEnabled = NO;
    self.lens.bounds = CGRectMake(0, 0, 72, 44);
    self.lens.layer.cornerRadius = 22;
    self.lens.clipsToBounds = YES;
    if (@available(iOS 26.0, *)) {
        self.lens.cornerConfiguration = [UICornerConfiguration configurationWithUniformRadius:[UICornerRadius fixedRadius:22]];
    }
    self.glint = reflectionLayer(self.lens);
    self.reflection = reflectionLayer(self.lens);
    self.rim = [CAGradientLayer layer];
    self.rim.frame = self.lens.bounds;
    self.rim.colors = @[(id)UIColor.whiteColor.CGColor, (id)UIColor.clearColor.CGColor,
                        (id)[UIColor.whiteColor colorWithAlphaComponent:.55].CGColor];
    CAShapeLayer *edge = [CAShapeLayer layer];
    edge.path = [UIBezierPath bezierPathWithRoundedRect:CGRectInset(self.lens.bounds, .45, .45) cornerRadius:21.55].CGPath;
    edge.fillColor = nil;
    edge.strokeColor = UIColor.whiteColor.CGColor;
    edge.lineWidth = .9;
    self.rim.mask = edge;
    [self.lens.layer addSublayer:self.rim];
    self.feedback = [[UISelectionFeedbackGenerator alloc] init];
    [self addSubview:self.lens];
    self.buttons = [[UIStackView alloc] initWithFrame:self.bounds];
    self.buttons.distribution = UIStackViewDistributionFillEqually;
    self.buttons.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
    [self addSubview:self.buttons];
    for (UIViewController *page in tabs.viewControllers) {
        UIButton *button = [UIButton buttonWithType:UIButtonTypeCustom];
        button.tag = self.buttons.arrangedSubviews.count;
        button.tintColor = [UIColor.labelColor colorWithAlphaComponent:.51];
        [button setImage:page.tabBarItem.image forState:UIControlStateNormal];
        [button addTarget:self action:@selector(press:event:) forControlEvents:UIControlEventTouchDown];
        [button addTarget:self action:@selector(choose:) forControlEvents:UIControlEventTouchUpInside];
        [button addTarget:self action:@selector(resetLens) forControlEvents:UIControlEventTouchCancel | UIControlEventTouchUpOutside];
        [self.buttons addArrangedSubview:button];
    }
    self.artwork = [[PicoLensArtwork alloc] initWithFrame:self.lens.bounds icons:(NSArray *)self.buttons.arrangedSubviews];
    [((UIVisualEffectView *)self.lens).contentView addSubview:self.artwork];
    self.aperture = [CAShapeLayer layer];
    self.aperture.fillRule = kCAFillRuleEvenOdd;
    self.buttons.layer.mask = self.aperture;
    UIPanGestureRecognizer *pan = [[UIPanGestureRecognizer alloc] initWithTarget:self action:@selector(drag:)];
    [self addGestureRecognizer:pan];
    [self registerForTraitChanges:@[UITraitUserInterfaceStyle.class] withAction:@selector(drawLens)];
    [self selectIndex:self.current animated:NO];
#if !__has_feature(objc_arc)
    [self.artwork release];
    [self.lens release];
    [self.buttons release];
    [self.feedback release];
    [pan release];
#endif
    return self;
}

// The finger owns position during a drag. Only the optical response and
// the final snap have inertia. A reversal never has to unwind a position spring.
- (CGFloat)step { return self.bounds.size.width / self.buttons.arrangedSubviews.count; }

- (void)drawLens {
    CGFloat step = self.step;
    CGFloat lift = MAX(-.10, MIN(1.12, self.lift));
    CGFloat stretch = MIN(1, fabs(self.flow));
    CGFloat raised = MAX(0, lift);
    CGFloat squash = MIN(1, MAX(0, -self.liftVelocity / 12));
    CGSize scale = CGSizeMake(.93 + .15 * lift + .15 * stretch + .18 * squash,
                               .95 + .28 * lift - .14 * stretch - .12 * squash);
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    self.lens.center = CGPointMake(self.positionX, 23);
    self.lens.transform = CGAffineTransformMakeScale(scale.width, scale.height);

    // The outlines stay fixed in screen space. The moving aperture exposes
    // the filled, refracted part only where the glass covers an icon.
    UIBezierPath *mask = [UIBezierPath bezierPathWithRect:self.buttons.bounds];
    CGRect opening = self.lens.frame;
    [mask appendPath:[UIBezierPath bezierPathWithRoundedRect:opening cornerRadius:opening.size.height/2]];
    self.aperture.frame = self.buttons.bounds;
    self.aperture.path = mask.CGPath;
    // On foreground restore UIKit updates this strip before the glass
    // content view. Use the strip's style for both halves of the same frame.
    BOOL dark = self.traitCollection.userInterfaceStyle == UIUserInterfaceStyleDark;
    UIColor *base = dark ? UIColor.blackColor : UIColor.whiteColor;
    self.artwork.layer.backgroundColor = [base colorWithAlphaComponent:MIN(.82, .30 + .40 * raised)].CGColor;
    CGFloat light = .018 + .024 * raised + .055 * self.flash;
    CGFloat x = .38 + .25 * self.flow + .17 * self.contact.x * raised;
    self.glint.startPoint = CGPointMake(x, .04 * self.contact.y * raised);
    self.glint.endPoint = CGPointMake(x+.32, .20);
    self.glint.opacity = light;
    self.reflection.startPoint = CGPointMake(1-x, 1);
    self.reflection.endPoint = CGPointMake(1-x+.28, 1.20);
    self.reflection.opacity = .62 * light;
    self.rim.startPoint = CGPointMake(x, 0);
    self.rim.endPoint = CGPointMake(1-x, 1);
    self.rim.opacity = .05 + .12*raised + .06*stretch;
    [self.artwork renderAt:self.positionX step:step scale:scale lift:MIN(1,raised+stretch) dark:dark];
    [CATransaction commit];
}

- (void)stopMotion {
    [self.clock invalidate];
    self.clock = nil;
    self.lastTime = 0;
}

#if !__has_feature(objc_arc)
- (void)dealloc {
    [_lens release];
    [_buttons release];
    [_rim release];
    [_artwork release];
    [_aperture release];
    [_glint release];
    [_reflection release];
    [_feedback release];
    [super dealloc];
}
#endif

- (void)didMoveToWindow {
    [super didMoveToWindow];
    if (!self.window) [self stopMotion];
}

- (void)tick:(CADisplayLink *)link {
    CGFloat dt = MIN(.05, link.targetTimestamp - (self.lastTime ?: link.timestamp));
    self.lastTime = link.targetTimestamp;
    CGFloat targetLift = self.trackingFinger ? 1 : 0;
    while (dt > 0) {
        CGFloat h = MIN(dt, 1.0/120);
        if (!self.dragging) {
            self.velocity += ((self.targetX-self.positionX)*690 - 36*self.velocity)*h;
            self.positionX += self.velocity*h;
        } else {
            // A stationary finger should leave a round lens, not a frozen smear.
            self.velocity *= exp(-24*h);
        }
        CGFloat flow = MAX(-1, MIN(1, self.velocity / (self.step * 11)));
        self.flow += (flow - self.flow) * (1 - exp(-30*h));
        self.flash *= exp(-10*h);
        self.liftVelocity += ((targetLift-self.lift)*760 - 30*self.liftVelocity)*h;
        self.lift += self.liftVelocity*h;
        dt -= h;
    }
    if (fabs(self.targetX-self.positionX)<.06 && fabs(self.velocity)<.5 &&
        self.flash < .002 && fabs(self.flow)<.002 && fabs(targetLift-self.lift)<.002 && fabs(self.liftVelocity)<.04) {
        self.positionX = self.targetX;
        self.lift = targetLift;
        self.velocity = self.flow = self.flash = self.liftVelocity = 0;
        [self stopMotion];
    }
    [self drawLens];
}

- (void)moveTo:(CGFloat)x lifted:(BOOL)lifted animated:(BOOL)animated {
    self.targetX = x;
    self.trackingFinger = lifted;
    if (!animated || UIAccessibilityIsReduceMotionEnabled() || !self.window) {
        [self stopMotion];
        self.positionX = x;
        self.velocity = self.flow = self.flash = self.lift = self.liftVelocity = 0;
        [self drawLens];
    } else if (!self.clock) {
        self.clock = [CADisplayLink displayLinkWithTarget:self selector:@selector(tick:)];
        [self.clock addToRunLoop:NSRunLoop.mainRunLoop forMode:NSRunLoopCommonModes];
    }
}

- (void)selectIndex:(NSInteger)index animated:(BOOL)animated {
    if (index < 0 || index >= self.buttons.arrangedSubviews.count) return;
    self.current = index;
    self.dragging = NO;
    for (UIView *b in self.buttons.arrangedSubviews) {
        b.accessibilityTraits = UIAccessibilityTraitButton | (b.tag == index ? UIAccessibilityTraitSelected : 0);
    }
    [self moveTo:self.step * (index + .5) lifted:NO animated:animated];
}

- (void)press:(UIButton *)button event:(UIEvent *)event {
    UITouch *touch = event.allTouches.anyObject;
    CGPoint point = touch ? [touch locationInView:button] : CGPointMake(self.step/2, 23);
    self.contact = CGPointMake(2 * point.x / self.step - 1, point.y / 23 - 1);
    self.flash = 1;
    self.preview = button.tag;
    // Give even a tap shorter than one refresh a visible lift and release.
    self.liftVelocity = MAX(15, self.liftVelocity);
    [self.feedback prepare];
    [self moveTo:(button.tag + .5) * self.step lifted:YES animated:YES];
}

- (void)resetLens {
    if (!self.dragging) [self selectIndex:self.current animated:YES];
}

- (void)choose:(UIButton *)button {
    // A short glint follows the glass as it seats on the destination.
    self.flash = .85;
    if (!self.dragging && button.tag != self.current) [self.feedback selectionChanged];
    [self selectIndex:button.tag animated:YES];
    if (self.tabs.selectedIndex == button.tag) return;
    self.tabs.selectedIndex = button.tag;
    if ([self.tabs.delegate respondsToSelector:@selector(tabBarController:didSelectViewController:)]) {
        [self.tabs.delegate tabBarController:self.tabs didSelectViewController:self.tabs.selectedViewController];
    }
}

- (void)drag:(UIPanGestureRecognizer *)pan {
    CGFloat step = self.step;
    CGPoint point = [pan locationInView:self];
    CGFloat finger = point.x;
    CGFloat x = MIN(self.bounds.size.width - step/2, MAX(step/2, finger));
    NSInteger index = (NSInteger)(x / step);
    if (pan.state == UIGestureRecognizerStateEnded) {
        self.velocity = MAX(-650, MIN(650, [pan velocityInView:self].x));
        [self choose:(UIButton *)self.buttons.arrangedSubviews[index]];
    } else if (pan.state == UIGestureRecognizerStateCancelled || pan.state == UIGestureRecognizerStateFailed) {
        self.dragging = NO;
        [self resetLens];
    } else {
        self.dragging = YES;
        self.contact = CGPointMake(MAX(-1, MIN(1, (finger - x)/32)), MAX(-1, MIN(1, point.y/23 - 1)));
        if (self.preview != index) {
            self.preview = index;
            [self.feedback selectionChanged];
            [self.feedback prepare];
        }
        // Soft, bounded travel beyond the outer icons.
        if (!UIAccessibilityIsReduceMotionEnabled()) x += 12 * tanh((finger - x) / 30);
        self.positionX = x;
        self.velocity = [pan velocityInView:self].x;
        [self moveTo:x lifted:YES animated:YES];
        [self drawLens];
    }
}
@end

static char stripKey;
UIView *picoStrip(UITabBarController *tabs) {
    return objc_getAssociatedObject(tabs, &stripKey);
}

void picoInstallStrip(UITabBarController *tabs, NSInteger index, NSString *label) {
    PicoTabStrip *strip = (PicoTabStrip *)picoStrip(tabs);
    if (!strip) {
        if (@available(iOS 18.0, *)) [tabs setTabBarHidden:YES animated:NO];
        else tabs.tabBar.hidden = YES;
        strip = [[PicoTabStrip alloc] initWithTabs:tabs];
        objc_setAssociatedObject(tabs, &stripKey, strip, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
        strip.translatesAutoresizingMaskIntoConstraints = NO;
        [tabs.view addSubview:strip];
        UILayoutGuide *safe = tabs.view.safeAreaLayoutGuide;
        [NSLayoutConstraint activateConstraints:@[
            [strip.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor],
            [strip.bottomAnchor constraintEqualToAnchor:safe.bottomAnchor constant:-2],
            [strip.heightAnchor constraintEqualToConstant:46],
            [strip.widthAnchor constraintEqualToConstant:258],
        ]];
#if !__has_feature(objc_arc)
        [strip release];
#endif
    }
    if (index >= 0 && index < strip.buttons.arrangedSubviews.count) {
        strip.buttons.arrangedSubviews[index].accessibilityLabel = label;
    }
}

void picoSyncStrip(UITabBarController *tabs) {
    PicoTabStrip *strip = (PicoTabStrip *)picoStrip(tabs);
    if (strip && strip.current != tabs.selectedIndex) [strip selectIndex:tabs.selectedIndex animated:YES];
}
