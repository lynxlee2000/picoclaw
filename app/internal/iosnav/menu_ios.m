#import <UIKit/UIKit.h>
#import <stdint.h>

extern void picoMessageMenuPick(uint64_t token, const char *actionID);
extern void picoSelectOverlayQuote(uint64_t token, const char *selectedText);
extern void picoSelectOverlayDismiss(uint64_t token);

static NSString *picoNSStringFromUTF8(const char *s) {
    if (!s) return @"";
    NSString *str = [NSString stringWithUTF8String:s];
    return str ?: @"";
}

static UIWindow *picoActiveWindow(void) {
    UIWindow *activeFallback = nil;
    UIWindow *otherKey = nil;
    UIWindow *otherFallback = nil;
    for (UIScene *scene in UIApplication.sharedApplication.connectedScenes) {
        if (![scene isKindOfClass:UIWindowScene.class]) continue;
        UIWindowScene *ws = (UIWindowScene *)scene;
        BOOL isForegroundActive = (ws.activationState == UISceneActivationStateForegroundActive);
        for (UIWindow *w in ws.windows) {
            if (w.isHidden) continue;
            if (isForegroundActive) {
                if (w.isKeyWindow) return w;
                if (!activeFallback) activeFallback = w;
            } else {
                if (w.isKeyWindow && !otherKey) otherKey = w;
                if (!otherFallback) otherFallback = w;
            }
        }
    }
    if (activeFallback) return activeFallback;
    if (otherKey) return otherKey;
    return otherFallback;
}

static UIImage *picoMenuSymbol(NSString *name) {
    UIImageSymbolConfiguration *cfg = [UIImageSymbolConfiguration configurationWithPointSize:16 weight:UIImageSymbolWeightRegular];
    UIImage *img = [UIImage systemImageNamed:name withConfiguration:cfg];
    if (!img && [name isEqualToString:@"selection.pin.in.out"]) {
        img = [UIImage systemImageNamed:@"text.cursor" withConfiguration:cfg];
    }
    return img;
}

// Formats Markdown inline styles while preserving exact line breaks and lists
// so in-place text selection keeps headings, bold, italic, code, and links.
static NSAttributedString *picoFormattedMarkdown(NSString *markdown, BOOL dark) {
    NSString *source = markdown ?: @"";
    NSMutableParagraphStyle *para = [[NSMutableParagraphStyle alloc] init];
    para.lineSpacing = 4;
    UIFont *baseFont = [UIFont systemFontOfSize:16 weight:UIFontWeightRegular];
    NSDictionary *baseAttrs = @{
        NSFontAttributeName: baseFont,
        NSForegroundColorAttributeName: UIColor.labelColor,
        NSParagraphStyleAttributeName: para,
    };

    NSMutableAttributedString *out = nil;
    if (@available(iOS 15.0, *)) {
        NSAttributedStringMarkdownParsingOptions *opts = [[NSAttributedStringMarkdownParsingOptions alloc] init];
        opts.interpretedSyntax = NSAttributedStringMarkdownInterpretedSyntaxInlineOnlyPreservingWhitespace;
        opts.failurePolicy = NSAttributedStringMarkdownParsingFailureReturnPartiallyParsedIfPossible;
        NSError *err = nil;
        NSAttributedString *parsed = [[NSAttributedString alloc] initWithMarkdown:[source dataUsingEncoding:NSUTF8StringEncoding]
                                                                          options:opts
                                                                          baseURL:nil
                                                                            error:&err];
#if !__has_feature(objc_arc)
        [opts release];
#endif
        if (parsed && parsed.length > 0) {
            out = [parsed mutableCopy];
        }
#if !__has_feature(objc_arc)
        [parsed release];
#endif
        if (out) {
            NSRange full = NSMakeRange(0, out.length);
            [out addAttributes:baseAttrs range:full];
            UIFont *boldFont = [UIFont systemFontOfSize:16 weight:UIFontWeightSemibold];
            UIFont *italicFont = [UIFont italicSystemFontOfSize:16];
            UIFont *monoFont = [UIFont monospacedSystemFontOfSize:14.5 weight:UIFontWeightRegular];
            UIColor *codeBg = [UIColor.labelColor colorWithAlphaComponent:dark ? 0.14 : 0.07];
            [out enumerateAttribute:NSInlinePresentationIntentAttributeName
                            inRange:full
                            options:0
                         usingBlock:^(id value, NSRange range, BOOL *stop) {
                if (![value isKindOfClass:NSNumber.class]) return;
                NSInlinePresentationIntent intent = ((NSNumber *)value).unsignedIntegerValue;
                if (intent & NSInlinePresentationIntentCode) {
                    [out addAttribute:NSFontAttributeName value:monoFont range:range];
                    [out addAttribute:NSBackgroundColorAttributeName value:codeBg range:range];
                } else if (intent & NSInlinePresentationIntentStronglyEmphasized) {
                    [out addAttribute:NSFontAttributeName value:boldFont range:range];
                } else if (intent & NSInlinePresentationIntentEmphasized) {
                    [out addAttribute:NSFontAttributeName value:italicFont range:range];
                }
                if (intent & NSInlinePresentationIntentStrikethrough) {
                    [out addAttribute:NSStrikethroughStyleAttributeName value:@(NSUnderlineStyleSingle) range:range];
                }
            }];
        }
    }
    if (!out) {
        out = [[NSMutableAttributedString alloc] initWithString:source attributes:baseAttrs];
    }
#if !__has_feature(objc_arc)
    [para release];
    return [out autorelease];
#else
    return out;
#endif
}

@interface PicoMessageMenuRow : UIControl
@property(nonatomic, copy) NSString *actionID;
@property(nonatomic, strong) UIView *highlightView;
@end

@implementation PicoMessageMenuRow
- (instancetype)initWithID:(NSString *)actionID title:(NSString *)title symbol:(NSString *)symbol disabled:(BOOL)disabled {
    if (!(self = [super initWithFrame:CGRectZero])) return nil;
    self.actionID = actionID;
    self.enabled = !disabled;
    self.accessibilityLabel = title;
    self.accessibilityTraits = UIAccessibilityTraitButton | (disabled ? UIAccessibilityTraitNotEnabled : 0);

    UIView *highlightView = [[UIView alloc] initWithFrame:CGRectZero];
    self.highlightView = highlightView;
#if !__has_feature(objc_arc)
    [highlightView release];
#endif
    self.highlightView.backgroundColor = [UIColor.labelColor colorWithAlphaComponent:0.08];
    self.highlightView.layer.cornerRadius = 12;
    self.highlightView.alpha = 0;
    self.highlightView.userInteractionEnabled = NO;
    self.highlightView.translatesAutoresizingMaskIntoConstraints = NO;
    [self addSubview:self.highlightView];

    UIImageView *iconView = [[UIImageView alloc] initWithFrame:CGRectZero];
    iconView.contentMode = UIViewContentModeScaleAspectFit;
    iconView.translatesAutoresizingMaskIntoConstraints = NO;
    iconView.image = picoMenuSymbol(symbol);
    iconView.tintColor = disabled ? UIColor.tertiaryLabelColor : UIColor.labelColor;
    [self addSubview:iconView];

    UILabel *label = [[UILabel alloc] initWithFrame:CGRectZero];
    label.text = title;
    label.font = [UIFont systemFontOfSize:16 weight:UIFontWeightRegular];
    label.textColor = disabled ? UIColor.tertiaryLabelColor : UIColor.labelColor;
    label.translatesAutoresizingMaskIntoConstraints = NO;
    [self addSubview:label];

    [NSLayoutConstraint activateConstraints:@[
        [self.heightAnchor constraintEqualToConstant:42],
        [self.highlightView.leadingAnchor constraintEqualToAnchor:self.leadingAnchor],
        [self.highlightView.trailingAnchor constraintEqualToAnchor:self.trailingAnchor],
        [self.highlightView.topAnchor constraintEqualToAnchor:self.topAnchor],
        [self.highlightView.bottomAnchor constraintEqualToAnchor:self.bottomAnchor],
        [iconView.leadingAnchor constraintEqualToAnchor:self.leadingAnchor constant:14],
        [iconView.centerYAnchor constraintEqualToAnchor:self.centerYAnchor],
        [iconView.widthAnchor constraintEqualToConstant:22],
        [iconView.heightAnchor constraintEqualToConstant:22],
        [label.leadingAnchor constraintEqualToAnchor:iconView.trailingAnchor constant:12],
        [label.trailingAnchor constraintEqualToAnchor:self.trailingAnchor constant:-14],
        [label.centerYAnchor constraintEqualToAnchor:self.centerYAnchor],
    ]];
#if !__has_feature(objc_arc)
    [iconView release];
    [label release];
#endif
    return self;
}

- (void)setHighlighted:(BOOL)highlighted {
    [super setHighlighted:highlighted];
    [UIView animateWithDuration:0.10 animations:^{
        self.highlightView.alpha = highlighted ? 1.0 : 0.0;
    }];
}

#if !__has_feature(objc_arc)
- (void)dealloc {
    [_actionID release];
    [_highlightView release];
    [super dealloc];
}
#endif
@end

// Floating Liquid Glass menu view alone — occupies ONLY its menu bounds so
// touches on the MyGo frosted backdrop and scrollable lifted card pass through.
@interface PicoFloatingMenuView : UIView
@property(nonatomic) BOOL dismissed;
@property(nonatomic) uint64_t token;
@end

static PicoFloatingMenuView *activeFloatingMenu;

@implementation PicoFloatingMenuView
- (void)dismissAnimated:(BOOL)animated {
    if (self.dismissed) return;
    self.dismissed = YES;
    if (activeFloatingMenu == self) activeFloatingMenu = nil;
    if (!animated) {
        [self removeFromSuperview];
        return;
    }
    [UIView animateWithDuration:0.18
                          delay:0
                        options:UIViewAnimationOptionCurveEaseOut | UIViewAnimationOptionBeginFromCurrentState
                     animations:^{
        self.alpha = 0;
        self.transform = CGAffineTransformMakeScale(0.86, 0.86);
    } completion:^(BOOL finished) {
        [self removeFromSuperview];
    }];
}

- (void)handleRowTap:(PicoMessageMenuRow *)row {
    if (!row.enabled || self.dismissed) return;
    UISelectionFeedbackGenerator *fb = [[UISelectionFeedbackGenerator alloc] init];
    [fb selectionChanged];
#if !__has_feature(objc_arc)
    [fb release];
#endif
    uint64_t tok = self.token;
    NSString *actionID = [row.actionID copy];
    [self dismissAnimated:YES];
    if (actionID.length > 0) {
        picoMessageMenuPick(tok, actionID.UTF8String);
    }
#if !__has_feature(objc_arc)
    [actionID release];
#endif
}

- (void)dealloc {
    if (activeFloatingMenu == self) activeFloatingMenu = nil;
#if !__has_feature(objc_arc)
    [super dealloc];
#endif
}
@end

void picoShowFloatingMenu(uint64_t token, float x, float y, float w, float h,
                          int count, const char **ids, const char **titles, const char **symbols, const int *disabled) {
    if (count <= 0) return;
    @autoreleasepool {
        NSMutableArray<NSString *> *idList = [NSMutableArray arrayWithCapacity:count];
        NSMutableArray<NSString *> *titleList = [NSMutableArray arrayWithCapacity:count];
        NSMutableArray<NSString *> *symbolList = [NSMutableArray arrayWithCapacity:count];
        NSMutableArray<NSNumber *> *disabledList = [NSMutableArray arrayWithCapacity:count];
        for (int i = 0; i < count; i++) {
            [idList addObject:picoNSStringFromUTF8(ids[i])];
            [titleList addObject:picoNSStringFromUTF8(titles[i])];
            [symbolList addObject:picoNSStringFromUTF8(symbols[i])];
            [disabledList addObject:@(disabled[i] != 0)];
        }

        dispatch_async(dispatch_get_main_queue(), ^{
            UIWindow *window = picoActiveWindow();
            if (!window) {
                picoMessageMenuPick(token, "");
                return;
            }
            if (activeFloatingMenu) {
                [activeFloatingMenu dismissAnimated:NO];
            }

            BOOL dark = window.traitCollection.userInterfaceStyle == UIUserInterfaceStyleDark;
            CGRect frame = CGRectMake(x, y, w, h);
            PicoFloatingMenuView *menuShadow = [[PicoFloatingMenuView alloc] initWithFrame:frame];
            menuShadow.token = token;
            menuShadow.layer.shadowColor = UIColor.blackColor.CGColor;
            menuShadow.layer.shadowOpacity = dark ? 0.42 : 0.16;
            menuShadow.layer.shadowRadius = 22;
            menuShadow.layer.shadowOffset = CGSizeMake(0, 10);
            menuShadow.alpha = 0;
            menuShadow.transform = CGAffineTransformMakeScale(0.86, 0.86);
            activeFloatingMenu = menuShadow;

            UIVisualEffect *menuEffect;
            if (@available(iOS 26.0, *)) {
                UIGlassEffect *glass = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
                glass.interactive = YES;
                menuEffect = glass;
            } else {
                menuEffect = [UIBlurEffect effectWithStyle:UIBlurEffectStyleSystemMaterial];
            }
            UIVisualEffectView *menuCard = [[UIVisualEffectView alloc] initWithEffect:menuEffect];
            menuCard.frame = menuShadow.bounds;
            menuCard.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
            menuCard.layer.cornerRadius = 22;
            menuCard.clipsToBounds = YES;
            if (@available(iOS 26.0, *)) {
                menuCard.cornerConfiguration = [UICornerConfiguration configurationWithUniformRadius:[UICornerRadius fixedRadius:22]];
            }

            UIStackView *stack = [[UIStackView alloc] initWithFrame:CGRectZero];
            stack.axis = UILayoutConstraintAxisVertical;
            stack.alignment = UIStackViewAlignmentFill;
            stack.distribution = UIStackViewDistributionFillEqually;
            stack.translatesAutoresizingMaskIntoConstraints = NO;
            [menuCard.contentView addSubview:stack];
            [NSLayoutConstraint activateConstraints:@[
                [stack.leadingAnchor constraintEqualToAnchor:menuCard.contentView.leadingAnchor constant:6],
                [stack.trailingAnchor constraintEqualToAnchor:menuCard.contentView.trailingAnchor constant:-6],
                [stack.topAnchor constraintEqualToAnchor:menuCard.contentView.topAnchor constant:6],
                [stack.bottomAnchor constraintEqualToAnchor:menuCard.contentView.bottomAnchor constant:-6],
            ]];

            for (NSUInteger i = 0; i < idList.count; i++) {
                PicoMessageMenuRow *row = [[PicoMessageMenuRow alloc] initWithID:idList[i]
                                                                           title:titleList[i]
                                                                          symbol:symbolList[i]
                                                                        disabled:disabledList[i].boolValue];
                [row addTarget:menuShadow action:@selector(handleRowTap:) forControlEvents:UIControlEventTouchUpInside];
                [stack addArrangedSubview:row];
#if !__has_feature(objc_arc)
                [row release];
#endif
            }

            [menuShadow addSubview:menuCard];
            [window addSubview:menuShadow];

            UIImpactFeedbackGenerator *impact = [[UIImpactFeedbackGenerator alloc] initWithStyle:UIImpactFeedbackStyleMedium];
            [impact impactOccurred];

            [UIView animateWithDuration:0.32
                                  delay:0
                 usingSpringWithDamping:0.82
                  initialSpringVelocity:0.6
                                options:UIViewAnimationOptionAllowUserInteraction
                             animations:^{
                menuShadow.alpha = 1;
                menuShadow.transform = CGAffineTransformIdentity;
            } completion:nil];

#if !__has_feature(objc_arc)
            [stack release];
            [menuCard release];
            [impact release];
            [menuShadow release];
#endif
        });
    }
}

void picoPositionFloatingMenu(float x, float y) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!activeFloatingMenu || activeFloatingMenu.dismissed) return;
        CGPoint center = CGPointMake(x + activeFloatingMenu.bounds.size.width / 2.0,
                                     y + activeFloatingMenu.bounds.size.height / 2.0);
        [UIView animateWithDuration:0.16 delay:0 options:UIViewAnimationOptionBeginFromCurrentState animations:^{
            activeFloatingMenu.center = center;
        } completion:nil];
    });
}

void picoDismissFloatingMenu(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (activeFloatingMenu) {
            [activeFloatingMenu dismissAnimated:YES];
        }
    });
}

// In-place formatted text selection card with native iOS blue selection handles,
// magnifier, and a custom "Quote" action inside the system edit menu.
@interface PicoSelectOverlayView : UIView <UITextViewDelegate>
@property(nonatomic, strong) UIView *cardShadow;
@property(nonatomic, strong) UITextView *textView;
@property(nonatomic, copy) NSString *quoteLabel;
@property(nonatomic) BOOL dismissed;
@property(nonatomic) uint64_t token;
@end

static PicoSelectOverlayView *activeSelectOverlay;

@implementation PicoSelectOverlayView
- (void)dismissNotify:(BOOL)notify {
    if (self.dismissed) return;
    self.dismissed = YES;
    _textView.delegate = nil;
    if (activeSelectOverlay == self) activeSelectOverlay = nil;
    uint64_t tok = self.token;
    [_textView resignFirstResponder];
    if (notify) {
        picoSelectOverlayDismiss(tok);
    }
    [UIView animateWithDuration:0.18 animations:^{
        self.alpha = 0;
    } completion:^(BOOL finished) {
        [self removeFromSuperview];
    }];
}

- (void)handleTapOutside:(UITapGestureRecognizer *)tap {
    CGPoint pt = [tap locationInView:self];
    if (CGRectContainsPoint(self.cardShadow.frame, pt)) return;
    [self dismissNotify:YES];
}

#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-implementations"
- (UIMenu *)textView:(UITextView *)textView editMenuForTextInRange:(NSRange)range suggestedActions:(NSArray<UIMenuElement *> *)suggestedActions {
    NSString *text = textView.text;
    if (range.length == 0 || self.quoteLabel.length == 0 || !text ||
        range.location == NSNotFound || range.location > text.length ||
        NSMaxRange(range) > text.length) {
        return [UIMenu menuWithChildren:suggestedActions];
    }
    NSString *selected = [[text substringWithRange:range] stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
    if (selected.length == 0) {
        return [UIMenu menuWithChildren:suggestedActions];
    }
    uint64_t tok = self.token;
    UIAction *quote = [UIAction actionWithTitle:self.quoteLabel
                                          image:picoMenuSymbol(@"arrowshape.turn.up.left")
                                     identifier:nil
                                        handler:^(__kindof UIAction *action) {
        PicoSelectOverlayView *current = activeSelectOverlay;
        if (!current || current.token != tok || current.dismissed) return;
        picoSelectOverlayQuote(tok, selected.UTF8String);
        [current dismissNotify:NO];
    }];
    NSMutableArray<UIMenuElement *> *all = [NSMutableArray arrayWithObject:quote];
    [all addObjectsFromArray:suggestedActions];
    return [UIMenu menuWithChildren:all];
}
#pragma clang diagnostic pop

- (void)dealloc {
    _textView.delegate = nil;
    if (activeSelectOverlay == self) activeSelectOverlay = nil;
#if !__has_feature(objc_arc)
    [_cardShadow release];
    [_textView release];
    [_quoteLabel release];
    [super dealloc];
#endif
}
@end

void picoShowSelectOverlay(uint64_t token, const char *markdownText, int isUser, float x, float y, float w, float h, const char *quoteLabel) {
    @autoreleasepool {
        NSString *body = picoNSStringFromUTF8(markdownText);
        NSString *quote = picoNSStringFromUTF8(quoteLabel);
        dispatch_async(dispatch_get_main_queue(), ^{
            UIWindow *window = picoActiveWindow();
            if (!window) {
                picoSelectOverlayDismiss(token);
                return;
            }
            if (activeSelectOverlay) {
                [activeSelectOverlay dismissNotify:NO];
            }

            CGRect bounds = window.bounds;
            UIEdgeInsets safe = window.safeAreaInsets;
            BOOL dark = window.traitCollection.userInterfaceStyle == UIUserInterfaceStyleDark;

            PicoSelectOverlayView *overlay = [[PicoSelectOverlayView alloc] initWithFrame:bounds];
            overlay.token = token;
            overlay.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
            overlay.quoteLabel = quote;
            overlay.alpha = 0;
            activeSelectOverlay = overlay;

            UITapGestureRecognizer *tap = [[UITapGestureRecognizer alloc] initWithTarget:overlay action:@selector(handleTapOutside:)];
            tap.cancelsTouchesInView = NO;
            [overlay addGestureRecognizer:tap];

            CGFloat topLimit = safe.top + 12;
            CGFloat bottomLimit = bounds.size.height - safe.bottom - 16;
            CGFloat cardW = MIN(MAX(w, 120.0), bounds.size.width - 32.0);
            CGFloat cardX = MAX(16.0, MIN(x, bounds.size.width - 16.0 - cardW));
            CGFloat maxH = MAX(80.0, bottomLimit - topLimit);

            UITextView *tv = [[UITextView alloc] initWithFrame:CGRectMake(0, 0, cardW, MAX(48.0, h))];
            tv.editable = NO;
            tv.selectable = YES;
            tv.delegate = overlay;
            tv.backgroundColor = isUser ? UIColor.secondarySystemBackgroundColor : UIColor.systemBackgroundColor;
            tv.textContainerInset = UIEdgeInsetsMake(14, 14, 14, 14);
            tv.attributedText = picoFormattedMarkdown(body, dark);
            CGSize fit = [tv sizeThatFits:CGSizeMake(cardW, CGFLOAT_MAX)];
            CGFloat cardH = MIN(MAX(MAX(h, fit.height), 48.0), maxH);
            tv.scrollEnabled = fit.height > cardH;
            tv.layer.cornerRadius = 18;
            tv.clipsToBounds = YES;
            if (@available(iOS 26.0, *)) {
                tv.cornerConfiguration = [UICornerConfiguration configurationWithUniformRadius:[UICornerRadius fixedRadius:18]];
            }
            overlay.textView = tv;

            CGFloat cardY = MAX(topLimit, MIN(y, bottomLimit - cardH));
            UIView *cardShadow = [[UIView alloc] initWithFrame:CGRectMake(cardX, cardY, cardW, cardH)];
            cardShadow.layer.shadowColor = UIColor.blackColor.CGColor;
            cardShadow.layer.shadowOpacity = dark ? 0.36 : 0.14;
            cardShadow.layer.shadowRadius = 20;
            cardShadow.layer.shadowOffset = CGSizeMake(0, 8);
            overlay.cardShadow = cardShadow;

            tv.frame = cardShadow.bounds;
            tv.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
            [cardShadow addSubview:tv];
            [overlay addSubview:cardShadow];
            [window addSubview:overlay];

            [UIView animateWithDuration:0.18 animations:^{
                overlay.alpha = 1;
            } completion:^(BOOL finished) {
                if (overlay.dismissed || activeSelectOverlay != overlay) return;
                [tv becomeFirstResponder];
                [tv selectAll:nil];
            }];

#if !__has_feature(objc_arc)
            [tap release];
            [tv release];
            [cardShadow release];
            [overlay release];
#endif
        });
    }
}

void picoDismissSelectOverlay(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (activeSelectOverlay) {
            [activeSelectOverlay dismissNotify:NO];
        }
    });
}
