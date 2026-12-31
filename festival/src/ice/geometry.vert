#version 300 es
precision highp float;
layout(location=0) in vec3 p;
layout(location=1) in vec3 n;
layout(location=2) in vec3 tint;
layout(location=3) in float surface;
layout(location=4) in vec2 st;
layout(location=5) in float motion;
layout(location=6) in float seed;
uniform vec4 camera;
uniform vec4 clock;
out vec3 color,normal,world;
out vec2 uv;
flat out int kind;
const float TAU=6.2831853;
mat2 turn(float a){return mat2(cos(a),sin(a),-sin(a),cos(a));}
void main(){
    float phase=clock.x*TAU/180.;
    int anim=int(motion);
    kind=int(surface);
    normal=n;
    vec3 w=p;
    color=tint;
    uv=st;
    if(anim==3 || anim==2){
        // Local quad offsets must remain parallel to the sensor.
        vec2 delta=anim==3?(st*2.-1.)*n.xy:vec2(0.);
        w.xy-=delta;
        mat2 spin=turn(-phase*4.);
        w.xz=spin*w.xz;
        normal.xz=spin*normal.xz;
        if(anim==3){
            float t=seed*11.+phase*39.;
            w.xz+=vec2(sin(t),cos(phase*26.+seed))*.009;
            w.y+=.012*cos(t);
            float beam=sin(seed*37.+phase*57.);
            float sparkle=pow(.5+.5*beam,6.);
            float swell=exp(-pow(abs((fract(clock.x/45.)-.5)*10.-w.y),2.));
            color*=.80+.27*cos(t)+sparkle*.94+clock.y*.24+swell*.34;
            if(kind==8) color*=.61+sparkle*1.32;
            if(w.z<0.)color*=.69;
            float filterSize=min(2.4,pow(camera.x,-.72));
            w.xy+=delta*filterSize;
            color/=filterSize*filterSize;
        }
    }else if(anim==20){
        // The presents describe a circle on a plane tilted toward the eye.
        float pitch=.28;
        vec3 center=vec3(0.,-2.49,0.);
        w-=center;
        w.yz=turn(-pitch)*w.yz;
        w.xz=turn(-2.*phase)*w.xz;
        w.yz=turn(pitch)*w.yz;
        w+=center;
        normal.yz=turn(-pitch)*normal.yz;
        normal.xz=turn(-2.*phase)*normal.xz;
        normal.yz=turn(pitch)*normal.yz;
    }else if(anim==21){
        color*=.91;
        float a=phase*5.+seed;
        w.x+=.13*(cos(a)-cos(seed));
        w.y+=.094*(sin(phase*13.+seed)-sin(seed));
        w.z+=.28*(sin(a)-sin(seed));
    }else if(anim==11){
        // Keep every point of a blossom in the same falling cycle.
        float rate=2.+floor(abs(seed)*.7);
        float drift=phase*rate;
        w.x+=.65*(sin(drift*2.+seed)-sin(seed))+.15*sin(drift*5.);
        w.z+=.54*(sin(drift*3.+seed)-sin(seed));
        w.y-=drift/TAU*16.;
        w.y+=16.*floor((8.-seed+drift/TAU*16.)/16.);
        color*=.81+.19*sin(phase*24.+seed);
    }else if(anim==12){
        color*=.96+.07*cos(phase*22.)+.17*clock.y;
    }
    w.xz=turn(clock.w)*w.xz;
    float d=1.-w.z/25.;
    world=w;
    gl_Position=vec4(w.xy*.2*camera.x/vec2(camera.w,1.)+camera.yz*d,-w.z*.042,d);
}
