#import <UIKit/UIKit.h>
#import <stdatomic.h>

void picoInstallKeyboardGuide(UIView *);
void picoInstallSwipe(UITabBarController *);
void picoInstallStrip(UITabBarController *, NSInteger, NSString *);
UIView *picoStrip(UITabBarController *);
void picoSyncStrip(UITabBarController *);

// The overlay needs the device insets without navigation or keyboard height.
// Publish both edges together without blocking MyGo on UIKit's main queue.
static _Atomic(uint64_t) drawerInsets;
// Observe the whole container. The strip itself is always inside the safe
// area, so its own insets may stay zero through a rotation.
@interface PicoInsetObserver : UIView
@end

@implementation PicoInsetObserver
- (void)didMoveToWindow {
    [super didMoveToWindow];
    [self publishInsets];
}
- (void)safeAreaInsetsDidChange {
    [super safeAreaInsetsDidChange];
    [self publishInsets];
}
- (void)publishInsets {
    UIWindow *window = self.window;
    if (!window) return;
    UIEdgeInsets safe = window.safeAreaInsets;
    atomic_store(&drawerInsets, ((uint64_t)ceil(safe.top) << 32) | (uint32_t)ceil(safe.bottom));
}
@end

static void styleNavBar(UINavigationBar *bar) {
    UINavigationBarAppearance *appearance = [[UINavigationBarAppearance alloc] init];
    [appearance configureWithTransparentBackground];
    appearance.backgroundColor = UIColor.clearColor;
    appearance.shadowColor = UIColor.clearColor;
    bar.standardAppearance = appearance;
    bar.scrollEdgeAppearance = appearance;
    bar.compactAppearance = appearance;
    if (@available(iOS 15.0, *)) {
        bar.compactScrollEdgeAppearance = appearance;
    }
    bar.translucent = YES;
#if !__has_feature(objc_arc)
    [appearance release];
#endif
}

// Main queue only. Avoid walking every scene and window on each pan sample.
static NSHashTable<UITabBarController *> *controllers;
static void observeTabs(UITabBarController *tabs) {
    if (!controllers) controllers = [[NSHashTable alloc] initWithOptions:NSPointerFunctionsWeakMemory capacity:1];
    if ([controllers containsObject:tabs]) return;
    [controllers addObject:tabs];
    for (UIViewController *page in tabs.viewControllers) {
        if ([page isKindOfClass:UINavigationController.class]) {
            styleNavBar(((UINavigationController *)page).navigationBar);
        }
    }
    picoInstallKeyboardGuide(tabs.view);
    PicoInsetObserver *observer = [[PicoInsetObserver alloc] initWithFrame:tabs.view.bounds];
    observer.userInteractionEnabled = NO;
    observer.autoresizingMask = UIViewAutoresizingFlexibleWidth | UIViewAutoresizingFlexibleHeight;
    [tabs.view insertSubview:observer atIndex:0];
#if !__has_feature(objc_arc)
    [observer release];
#endif
}

uint64_t picoDrawerInsets(void) { return atomic_load(&drawerInsets); }


// An accessibility label must not become a visible navigation title.
void picoTabLabel(int index, const char *label) {
    @autoreleasepool {
        NSString *text = label ? ([NSString stringWithUTF8String:label] ?: @"") : @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            for (UIScene *scene in UIApplication.sharedApplication.connectedScenes) {
                if (![scene isKindOfClass:UIWindowScene.class]) continue;
                for (UIWindow *window in ((UIWindowScene *)scene).windows) {
                    for (UIViewController *child in window.rootViewController.childViewControllers) {
                        if (![child isKindOfClass:UITabBarController.class]) continue;
                        NSArray<UIViewController *> *pages = ((UITabBarController *)child).viewControllers;
                        if (index >= 0 && index < pages.count) {
                            observeTabs((UITabBarController *)child);
                            if ([pages[index] isKindOfClass:UINavigationController.class]) {
                                styleNavBar(((UINavigationController *)pages[index]).navigationBar);
                            }
                            pages[index].tabBarItem.accessibilityLabel = text;
                            picoInstallStrip((UITabBarController *)child, index, text);
                            if (index == 0) picoInstallSwipe((UITabBarController *)child);
                        }
                    }
                }
            }
        });
    }
}

void picoDrawerBars(float progress) {
    dispatch_async(dispatch_get_main_queue(), ^{
        for (UITabBarController *tabs in controllers) {
            picoSyncStrip(tabs);
            UIView *bar = picoStrip(tabs);
            CGFloat alpha = 1 - progress;
            bar.alpha = alpha * alpha;
            bar.userInteractionEnabled = progress == 0;
            bar.accessibilityElementsHidden = progress > 0;
        }
    });
}
