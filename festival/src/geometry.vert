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
mat2 rotation(float a){return mat2(cos(a),sin(a),-sin(a),cos(a));}

void main(){
    float time=clock.x;
    float phase=time*TAU/180.;
    vec3 w=p;
    normal=n; kind=int(surface);
    color=tint; uv=st;
    int anim=int(motion);
    if(anim==1){
        float pulse=0.87+0.19*sin(phase*23.+seed*13.);
        float travel=sin(phase*9.-w.y*.36);
        float crest=exp(-pow(abs((fract(time/45.)-.5)*12.-w.y),2.)*.77);
        color*=pulse+clock.y*(.85+.36*travel)+crest*1.22;
    } else if(anim==2||anim==3){
        // Spin the tree and its ornaments together. Face light sprites towards
        // the eye even when their points of attachment face away.
        bool sprite=kind==7||kind==8;
        vec2 offset=sprite?(st-.5)*2.*n.xy:vec2(0.);
        w.xy-=offset;
        mat2 spin=rotation(-phase*4.);
        mat2 tilt=rotation(.128);
        w.xz=spin*w.xz;
        w.yz=tilt*w.yz;
        w.xy+=offset;
        if(!sprite){
            normal.xz=spin*normal.xz;
            normal.yz=tilt*normal.yz;
        }
        if(anim==3){
            float crest=exp(-.8*pow(abs((fract(time/45.)-.5)*12.-p.y),2.));
            color*=.82+.28*sin(phase*27.+seed*13.)+clock.y*.35+crest*.68;
        }
    } else if(anim==13){
        // Fold a thin ribbon along the horizon, with independently drifting rays.
        float x=st.x, h=st.y;
        float a=phase*3.+seed*2.1;
        float ridge=.44+.091*seed+.161*cos(x*3.54+a+.48*sin(x*3.+phase*2.))
                   +.06*sin(5.6*x-phase*2.+seed*2.)+.08*sin(phase*4.+seed*7.);
        w=vec3(10.*x,10.*(ridge+h),-25.);
        uv.x=x+.051*sin(9.*x-phase*3.)+.03*sin(12.*x+phase*5.+seed);
        color*=.56+.38*sin(9.*x+seed+phase*5.);
    } else if(anim==4){
        // Wrap the center once for all vertices of a falling flake.
        w.y+=mod(seed+8.-time*(2./3.),20.)-8.-seed;
        w.x+=.24*sin(phase*16.+seed)+.13*sin(phase*29.+p.z);
        color*=.81+.22*sin(phase*14.+seed);
    }
    w.xz=rotation(clock.w)*w.xz;
    float d=1.-w.z/25.;
    world=w;
    gl_Position=vec4(w.xy*.2*camera.x/vec2(camera.w,1.)+camera.yz*d,-w.z*.042,d);
}
