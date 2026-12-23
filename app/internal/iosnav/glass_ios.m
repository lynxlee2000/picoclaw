#import <UIKit/UIKit.h>

// PicoBot has one chat window. Keep its backing view alive across drafts;
// MyGo embeds it below the editor and owns layout, clipping and visibility.
uintptr_t picoComposerGlass(void) {
    static UIVisualEffectView *glass;
    void (^create)(void) = ^{
        if (@available(iOS 26.0, *)) {
            if (!glass) {
                UIGlassEffect *effect = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
                glass = [[UIVisualEffectView alloc] initWithEffect:effect];
                glass.userInteractionEnabled = NO;
                glass.accessibilityElementsHidden = YES;
                glass.cornerConfiguration = [UICornerConfiguration configurationWithUniformRadius:[UICornerRadius fixedRadius:26]];
            }
        }
    };
    if (NSThread.isMainThread) create();
    else dispatch_sync(dispatch_get_main_queue(), create);
    return (uintptr_t)(__bridge void *)glass;
}
