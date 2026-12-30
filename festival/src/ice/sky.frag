#version 300 es
precision highp float;
uniform vec4 camera;
in vec2 st;
out vec4 frag;

// The sky and distant dust are drawn once into the cached background.
vec3 cell(vec2 p) {
    vec3 a=fract(p.xyx*vec3(.1031,.1030,.0973));
    a+=dot(a,a.yxz+33.33);
    return fract((a.xxy+a.yxx)*a.zyx);
}
float field(vec2 p) {
    vec2 i=floor(p), f=fract(p);
    f=f*f*(3.-2.*f);
    return mix(mix(cell(i).x,cell(i+vec2(1.,0.)).x,f.x),
               mix(cell(i+vec2(0.,1.)).x,cell(i+1.).x,f.x),f.y);
}
float clouds(vec2 p) {
    float a=.49, sum=0.;
    for(int i=0;i<6;i++){
        sum+=a*field(p);
        p=mat2(1.67,1.24,-1.24,1.67)*p+vec2(13.9,2.7);
        a*=.53;
    }
    return sum;
}
float patchLight(vec2 p,vec2 center,vec2 size) {
    vec2 d=(p-center)/size;
    return exp(-dot(d,d));
}
float glare(vec2 d) {
    vec2 a=abs(d);
    return .8*exp(-dot(d,d)*5300.)+.22*exp(-dot(d,d)*530.)
         + .61*exp(-min(a.x,a.y)*355.-max(a.x,a.y)*22.);
}

// Integrate point luminosity over the pixel footprint at smaller scales.
float points(vec2 p,float span,float frequency,float radius) {
    vec2 q=p*frequency;
    vec3 r=cell(floor(q));
    vec2 d=fract(q)-(.18+.64*r.xy);
    float size=radius*radius*(.3+.85*r.y);
    float pixel=span*frequency;
    float width=size+.15*pixel*pixel;
    float intensity=.12+.88*r.z*r.z*r.z;
    return intensity*size/width*exp2(-dot(d,d)/width);
}

void main(){
    vec2 p=(st*2.-1.-camera.yz)*vec2(camera.w,1.)*5./camera.x;
    float span=dFdx(p.x);
    vec2 drift=vec2(field(.85*p+16.),field(.85*p-23.))-.5;
    vec2 q=p+drift*.56;
    float f=clouds(q*1.2+7.4);
    float haze=smoothstep(.23,.78,f);
    vec3 color=vec3(.014,.035,.106);
    // The Milky Way crosses the upper left. Split cold wisps from the
    // softer purple cloud behind them and leave the opposite corner dark.
    float mist=patchLight(q,vec2(-4.12,2.84),vec2(2.85,1.43));
    float blue=patchLight(q,vec2(-4.92,3.16),vec2(3.7,2.48))
              +.59*patchLight(q,vec2(-.5,3.24),vec2(2.37,1.82));
    float lanes=clouds(p*1.97+drift*.9+3.1);
    color+=vec3(.023,.055,.121)*(.1+haze)*blue;
    color+=vec3(.158,.117,.27)*(.43+.71*haze)*mist;
    color+=vec3(.045,.061,.178)*patchLight(q,vec2(-.85,3.12),vec2(1.86,1.05));
    color+=vec3(.008,.083,.204)*smoothstep(.48,.78,lanes)*(.22+.58*haze)*(1.-.76*mist)*blue;
    color+=vec3(.014,.035,.081)*(.16+.84*haze)*exp(-.15*p.y*p.y);

    vec3 stars=vec3(.47,.63,1.)*(.87*points(p+11.2,span,2.9,.032)
                       +.50*points(p-5.3,span,5.9,.041)
                       +.11*points(p,span,2.1,.099));
    float flares=glare(p-vec2(4.98,3.41))+.69*glare(p-vec2(6.38,1.75))
                +.77*glare(p-vec2(-1.84,4.55))+.46*glare(p-vec2(8.54,4.54));
    color+=stars+vec3(.86,.9,1.)*flares;

    // Project the far side of the plane towards a diffuse horizon. The
    // changing scale compresses each successive turn of the dust spiral.
    float depth=2.52+p.y;
    float fade=1.-smoothstep(-.53,.35,p.y);
    if(fade>0.){
        vec2 plane=vec2(p.x,depth*4.)/max(.16,1.-.276*depth);
        float distanceToTree=length(plane);
        float ring=distanceToTree+1.05*lanes+.39*sin(.65*plane.x+.9*plane.y);
        float arc=exp(-.36*(ring-7.1)*(ring-7.1));
        float cloud=patchLight(q,vec2(-6.89,-2.28),vec2(1.58,1.53))
                   +patchLight(q,vec2(5.33,-1.94),vec2(1.58,1.44));
        float core=patchLight(p,vec2(.0,-2.62),vec2(2.23,.58));
        float pool=patchLight(p,vec2(.0,-2.45),vec2(10.,2.05));
        float tide=.55+.45*sin(2.1*ring+plane.x*.41);
        color+=fade*(vec3(.123,.093,.245)*(.42+.69*haze)*cloud
                   + vec3(.046,.054,.114)*(.19+haze+.42*arc)*pool
                   + vec3(.045,.045,.09)*core);
        float glitter=points(p-1.45,span,19.6,.146)+points(p+16.5,span,31.3,.117);
        float flecks=points(p+3.65,span,9.33,.113);
        float front=smoothstep(.0,4.1,-p.y);
        float current=.37+.53*haze+.4*lanes+.3*tide;
        float dust=glitter*(.41+.39*front+.24*arc+1.49*core)
                  +flecks*(.32+1.15*front);
        color+=mix(vec3(.26,.44,1.),vec3(.67,.49,1.),lanes)
              *fade*current*dust*(.57+.46*pool+.61*core);
    }
    frag=vec4(color,1.);
}
