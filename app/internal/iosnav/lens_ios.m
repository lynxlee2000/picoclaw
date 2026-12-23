#import "lens_ios.h"

enum { IconSize = 96, LensWidth = 216, LensHeight = 132 };
typedef struct { uint8_t pixels[IconSize * IconSize]; } IconMask;

// Fill the closed regions of each outline once. An open path (the feed
// waves) gets a heavier stroke, while the outline outside stays unchanged.
static void prepareMask(IconMask *mask, UIImage *icon) {
    CGContextRef c = CGBitmapContextCreate(mask->pixels, IconSize, IconSize, 8,
                                          IconSize, NULL, (CGBitmapInfo)kCGImageAlphaOnly);
    if (!c) return;
    CGContextDrawImage(c, CGRectMake(0,0,IconSize,IconSize), icon.CGImage);
    CGContextRelease(c);
    uint8_t *p = mask->pixels;
    bool outside[IconSize * IconSize] = {true};
    int queue[IconSize * IconSize] = {0};
    int count = 1;
    for (int i=0; i<count; i++) {
        int a=queue[i];
        int neighbors[]={a-IconSize,a+IconSize,a-1,a+1};
        for (int j=0;j<4;j++) {
            int b=neighbors[j];
            if (b<0 || b>=IconSize*IconSize || outside[b] || p[b]>=128) continue;
            outside[b]=true;
            queue[count++]=b;
        }
    }
    for (int i=0;i<IconSize*IconSize;i++) if (!outside[i]) p[i]=255;
    IconMask source=*mask;
    for (int i=IconSize+1;i<IconSize*(IconSize-1)-1;i++) {
        p[i]=MAX(p[i],MAX(MAX(source.pixels[i-1],source.pixels[i+1]),
                          MAX(source.pixels[i-IconSize],source.pixels[i+IconSize])));
    }
}

static inline float sampleMask(const IconMask *m,float x,float y) {
    if (x<0 || y<0 || x>=IconSize-1 || y>=IconSize-1) return 0;
    int ix=(int)x, iy=(int)y;
    float u=x-ix,v=y-iy;
    const uint8_t *p=m->pixels+iy*IconSize+ix;
    return (1-v)*((1-u)*p[0]+u*p[1])+v*((1-u)*p[IconSize]+u*p[IconSize+1]);
}

@implementation PicoLensArtwork {
    IconMask *_icons;
    NSInteger _count;
    CGContextRef _bitmap;
}

- (instancetype)initWithFrame:(CGRect)frame icons:(NSArray<UIButton *> *)buttons {
    if (!(self=[super initWithFrame:frame])) return nil;
    self.userInteractionEnabled=NO;
    self.opaque=NO;
    _count=buttons.count;
    _icons=calloc(_count,sizeof(IconMask));
    if (!_icons) return nil;
    for (NSInteger i=0;i<_count;i++) prepareMask(&_icons[i],[buttons[i] imageForState:UIControlStateNormal]);
    CGColorSpaceRef rgb=CGColorSpaceCreateDeviceRGB();
    _bitmap=CGBitmapContextCreate(NULL,LensWidth,LensHeight,8,LensWidth*4,rgb,
                                  kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGColorSpaceRelease(rgb);
    return self;
}

- (void)dealloc {
    if (_bitmap) CGContextRelease(_bitmap);
    free(_icons);
#if !__has_feature(objc_arc)
    [super dealloc];
#endif
}

- (void)renderAt:(CGFloat)x step:(CGFloat)step scale:(CGSize)scale lift:(CGFloat)lift dark:(BOOL)dark {
    if (!_bitmap || !_count) return;
    uint8_t *pixels=CGBitmapContextGetData(_bitmap);
    memset(pixels,0,LensWidth*LensHeight*4);
    float size=25+3*lift, factor=IconSize/size;
    // Sample only the small portion of each glyph intersecting the lens.
    for (NSInteger i=0;i<_count;i++) {
        float dx=(i+.5)*step-x;
        float half=size*.5f+7;
        int first=MAX(0,(int)floorf(LensWidth*.5f+3*(dx-half)/scale.width));
        int last=MIN(LensWidth,(int)ceilf(LensWidth*.5f+3*(dx+half)/scale.width));
        if(first>=last) continue;
        for(int row=0;row<LensHeight;row++) {
            float py=(row+.5f-LensHeight*.5f)/3*scale.height;
            if(fabsf(py)>half) continue;
            for(int col=first;col<last;col++) {
                float px=(col+.5f-LensWidth*.5f)/3*scale.width;
                // Work in unscaled lens coordinates: the horizontal and
                // vertical spring scales differ, so the end caps are ellipses.
                float lx=px/scale.width, ly=py/scale.height;
                float nx=lx-fminf(14,fmaxf(-14,lx));
                float r=sqrtf(nx*nx+ly*ly);
                float edge=fminf(1,fmaxf(0,(r-11)/11));
                float bend=lift*edge*edge;
                float k=bend/fmaxf(1,r);
                // Pull the inner image outward at the bevel, with a slightly
                // different path length for red and blue light.
                float u=(px-dx-4.5f*k*nx)*factor+IconSize*.5f-.5f;
                float v=(py-6.5f*k*ly)*factor+IconSize*.5f-.5f;
                float du=-nx*k*factor*1.05f, dv=-ly*k*factor*1.05f;
                const IconMask *m=&_icons[i];
                uint8_t red=sampleMask(m,u+du,v+dv);
                uint8_t green=sampleMask(m,u,v);
                uint8_t blue=sampleMask(m,u-du,v-dv);
                uint8_t a=MAX(red,MAX(green,blue));
                // Keep a broad green response to avoid pure red/blue pixels
                // when one wavelength crosses the glyph before the others.
                red=(4*red+a)/5;
                green=(2*green+3*a)/5;
                blue=(9*blue+a)/10;
                uint8_t *p=pixels+4*(row*LensWidth+col);
                p[0]=dark?red:a-red;
                p[1]=dark?green:a-green;
                p[2]=dark?blue:a-blue;
                p[3]=a;
            }
        }
    }
    CGImageRef frame=CGBitmapContextCreateImage(_bitmap);
    self.layer.contents=(__bridge id)frame;
    CGImageRelease(frame);
}
@end
