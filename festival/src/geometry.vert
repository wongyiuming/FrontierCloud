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
uniform vec3 spine[25];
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
        // Wrap the center once for all vertices of a falling flake or petal.
        w.y+=mod(seed+8.-time*(2./3.),20.)-8.-seed;
        w.x+=.24*sin(phase*16.+seed)+.13*sin(phase*29.+p.z);
        color*=.81+.22*sin(phase*14.+seed);
    } else if(anim==5){
        float k=clamp(w.x*3.,0.,23.999);
        int i=int(floor(k));
        vec3 dx=normalize(mix(spine[i+1]-spine[max(0,i-1)],
            spine[min(24,i+2)]-spine[i],fract(k)));
        vec3 z=normalize(cross(dx,vec3(0.,1.,0.)));
        vec3 y=cross(z,dx);
        vec3 center=mix(spine[i],spine[i+1],fract(k));
        float flutter=seed*.076*sin(phase*31.-k*.35);
        w=center+y*p.y+z*(p.z+flutter)+dx*min(p.x,0.);
        normal=dx*n.x+y*n.y+z*n.z;
    } else if(anim==6){
        float a=seed*TAU+phase*4.+.17;
        float b=sin(seed*145.)*.45;
        w.xy=rotation(.43*sin(2.*a))*w.xy;
        w.x*=sign(sin(a));
        w+=vec3(6.3*cos(a),-1.48+.86*sin(a*2.)+b+.15*sin(phase*17.+seed*4.),sin(a)*2.-3.95+b);
    } else if(anim==7||anim==8||anim==9){
        float wind=sin(phase*11.+seed-.6*float(anim==8));
        float reach=float(anim==8)*.077+.033;
        w.x+=wind*reach;
        if(anim==9) w.y+=.052*sin(phase*11.+seed*.4);
    } else if(anim==10){
        float group=floor(seed/1000.);
        float k=mod(seed,1000.);
        float age=mod(time-group*4.3-3.,30.);
        float a=k*2.39996;
        float progress=clamp((age-.9)/3.2,0.,1.);
        float intensity=(1.-progress)*(1.-progress)*1.7;
        w.y-= (1.-smoothstep(0.,.9,age))*4.8 + 1.34*progress*progress;
        w.xy+=vec2(sin(a),cos(a))*(1.-pow(1.-progress,3.))*(1.6+.59*cos(k*1.47))*sqrt(k/134.);
        color*=intensity*step(.9,age)+step(k,.5);
        if(age>4.1) color=vec3(0.);
    } else if(anim>=15 && anim<=18){
        // The eyes and accessories share the parent's pivot and breathing cycle.
        if(anim==16){
            float blink=smoothstep(.994,.9998,abs(sin(phase*23.+seed*.63)));
            w.y=mix(w.y,-.955,blink*.94);
            w.z+=blink*.005;
            if(kind==2) color=mix(color,vec3(.09,.035,.05),smoothstep(.38,.86,blink));
        }else if(anim==17){
            vec2 elbow=vec2(1.87*seed,-2.25);
            mat2 wave=rotation((seed>0.?.116:.045)*sin(phase*67.+seed));
            w.xy=wave*(w.xy-elbow)+elbow;
            normal.xy=wave*normal.xy;
        }else if(anim==18){
            float tip=smoothstep(-.34,.84,w.y);
            w.x+=.068*tip*sin(phase*49.+p.x*2.);
        }
        vec2 neck=vec2(seed*1.21,-1.71);
        float h=smoothstep(-3.16,-1.81,p.y);
        mat2 sway=rotation(.032*h*sin(phase*28.+seed*1.72));
        w.xy=sway*(w.xy-neck)+neck;
        normal.xy=sway*normal.xy;
        w.y+=.032*h*sin(phase*52.+seed*.87);
    } else if(anim==11){
        w.x+=.72*sin(phase*14.+seed);
        w.y+=mod(seed+4.3-time*.5,10.)-4.3-seed;
    }
    w.xz=rotation(clock.w)*w.xz;
    float d=1.-w.z/25.;
    world=w;
    gl_Position=vec4(w.xy*.2*camera.x/vec2(camera.w,1.)+camera.yz*d,-w.z*.042,d);
}
