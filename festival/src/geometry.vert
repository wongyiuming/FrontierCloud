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
        float a=1.41-phase*6.+seed;
        if(anim==3) w.xy+=rotation(-phase*210.)*vec2(.065,0.);
        w.xz=rotation(a-1.570796)*w.xz+vec2(cos(a)*4.5,sin(a)*3.75);
        normal.xz=rotation(a-1.570796)*normal.xz;
    } else if(anim==4){
        // Wrap the center once for all vertices of a falling flake or petal.
        w.y+=mod(seed+8.-time*(2./3.),20.)-8.-seed;
        w.x+=.24*sin(phase*16.+seed);
    } else if(anim==5){
        float k=clamp(w.x*3.,0.,23.999);
        int i=int(floor(k));
        vec3 dx=normalize(spine[i+1]-spine[i]);
        vec3 z=normalize(cross(dx,vec3(0.,1.,0.)));
        vec3 y=cross(z,dx);
        vec3 center=mix(spine[i],spine[i+1],fract(k));
        float flutter=float(kind==12)*uv.y*.142*sin(phase*31.-k*.35);
        w=center+y*p.y+z*(p.z+flutter)+dx*min(p.x,0.);
        normal=dx*n.x+y*n.y+z*n.z;
    } else if(anim==6){
        float a=seed*TAU+phase*4.+.17;
        float b=sin(seed*145.)*.45;
        w.xy=rotation(.43*sin(2.*a))*w.xy;
        w.x*=sign(sin(a));
        w+=vec3(7.4*cos(a),.65+2.*sin(a*2.)+b+.23*sin(phase*21.+seed*5.),sin(a)*5.-2.+b);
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
    } else if(anim==11){
        w.x+=.72*sin(phase*14.+seed);
        w.y+=mod(seed+4.3-time*.5,10.)-4.3-seed;
    }
    w.xz=rotation(clock.w)*w.xz;
    float d=1.-w.z/25.;
    world=w;
    gl_Position=vec4(w.xy*.2*camera.x/vec2(camera.w,1.)+camera.yz*d,-w.z*.042,d);
}
