#import <UIKit/UIKit.h>
#import <objc/runtime.h>

UIView *picoStrip(UITabBarController *);
extern void picoChatPan(float progress, int ended, int commit);

@interface PicoChatSwipe : NSObject <UIGestureRecognizerDelegate>
@end

@implementation PicoChatSwipe
- (BOOL)gestureRecognizerShouldBegin:(UIGestureRecognizer *)recognizer {
    UIPanGestureRecognizer *pan = (UIPanGestureRecognizer *)recognizer;
    CGPoint velocity = [pan velocityInView:pan.view];
    CGPoint pos = [pan locationInView:pan.view];
    CGFloat bottom = CGRectGetMaxY(pan.view.safeAreaLayoutGuide.layoutFrame);
    CGFloat keyboard = CGRectGetMinY(pan.view.keyboardLayoutGuide.layoutFrame);
    CGFloat limit = MIN(bottom - 110, keyboard - 64);
    UIViewController *root = (UIViewController *)pan.view.nextResponder;
    if (![root isKindOfClass:UIViewController.class] || !picoStrip(root.tabBarController).userInteractionEnabled) return NO;
    return pos.y < limit && velocity.x > 1.6 * fabs(velocity.y);
}

- (void)panChat:(UIPanGestureRecognizer *)pan {
    CGFloat width = MAX(1, CGRectGetWidth(pan.view.bounds));
    CGFloat x = [pan translationInView:pan.view].x;
    CGFloat vx = [pan velocityInView:pan.view].x;
    BOOL ended = pan.state == UIGestureRecognizerStateEnded;
    BOOL cancel = pan.state == UIGestureRecognizerStateCancelled || pan.state == UIGestureRecognizerStateFailed;
    picoChatPan(x / width, ended || cancel, ended && x > 24 && x + vx * 0.15 > width * 0.3);
}

@end

void picoInstallSwipe(UITabBarController *tabs) {
    static char key;
    UINavigationController *nav = (UINavigationController *)tabs.viewControllers.firstObject;
    if (![nav isKindOfClass:UINavigationController.class]) return;
    UIViewController *root = nav.viewControllers.firstObject;
    if (!root || objc_getAssociatedObject(root, &key)) return;
    PicoChatSwipe *handler = [[PicoChatSwipe alloc] init];
    objc_setAssociatedObject(root, &key, handler, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
    UIPanGestureRecognizer *pan = [[UIPanGestureRecognizer alloc] initWithTarget:handler action:@selector(panChat:)];
    pan.maximumNumberOfTouches = 1;
    pan.delegate = handler;
    [root.view addGestureRecognizer:pan];
#if !__has_feature(objc_arc)
    [handler release];
    [pan release];
#endif
}
