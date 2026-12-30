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
const float TAU=6.283185307;
mat2 turn(float a){return mat2(cos(a),sin(a),-sin(a),cos(a));}

// Fit a rest-pose bone to the two solved joint positions.
void bone(inout vec2 pt,vec2 a,vec2 b,vec2 c,vec2 d){
    vec2 along=normalize(b-a),axis=normalize(d-c);
    vec2 across=vec2(-along.y,along.x),side=vec2(-axis.y,axis.x);
    pt=c+(d-c)*dot(pt-a,along)/length(b-a)+side*dot(pt-a,across);
    normal.xy=axis*dot(normal.xy,along)+side*dot(normal.xy,across);
}
void main(){
    float phase=clock.x*TAU/180.;
    float crank=-phase*90.+.44;
    float wheel=-phase*144.;
    int anim=int(motion);
    kind=int(surface);
    normal=n;
    vec3 w=p;
    color=tint;
    uv=st;
    if(anim==2){
        float blink=seed*smoothstep(.995,.99995,cos(phase*39.+2.1));
        w.y=mix(w.y,2.46,blink*.96);
        mat2 nod=turn(.026*sin(2.*crank)+.044*sin(phase*15.)+.08*clock.y);
        vec2 neck=vec2(.04,1.72);
        w.xy=neck+nod*(w.xy-neck);
        normal.xy=nod*normal.xy;
    }else if(anim==3){
        w.y+=.126*seed*sin(crank*3.-seed*6.);
        w.z+=.098*seed*cos(phase*85.-seed*5.);
    }else if(anim>=4 && anim<=6){
        vec2 hip=vec2(-.58,.24),knee=vec2(.12,-.55),ankle=vec2(-.23,-1.69);
        vec2 foot=ankle+turn(crank)*vec2(.53*sign(p.z),0.);
        // Equal-length links reach the pedal throughout the crank revolution.
        vec2 ray=foot-hip;
        vec2 joint=hip+.5*ray+normalize(vec2(-ray.y,ray.x))*sqrt(max(0.,1.26*1.26-.25*dot(ray,ray)));
        if(anim==4) bone(w.xy,hip,knee,hip,joint);
        else if(anim==5) bone(w.xy,knee,ankle,joint,foot);
        else w.xy+=foot-ankle;
    }else if(anim==7||anim==8){
        vec2 center=anim==7?vec2(1.65*seed,-2.10):vec2(-.23,-1.84);
        mat2 roll=turn(anim==7?wheel:crank);
        w.xy=center+roll*(w.xy-center);
        normal.xy=roll*normal.xy;
    }else if(anim==9){
        // Shore birds glide behind the bike. Each pair of wings shares a pivot.
        w.y+=.21*sin(phase*13.+seed)+abs(st.x)*.21*sin(phase*97.+seed);
        w.x+=mod(seed+phase*3./TAU*48.+24.,48.)-24.-seed;
    }else if(anim==10){
        w.x+=mod(seed-phase*180.+2.5*TAU,5.*TAU)-2.5*TAU-seed;
    }else if(anim==11){
        w.x+=mod(seed-phase*2./TAU*48.+24.,48.)-24.-seed;
        w.y+=.037*sin(phase*41.+seed);
    }
    if(anim>0 && anim<=8){
        mat2 yaw=turn(.19+clock.w+.074*sin(phase*6.));
        w.xz=yaw*w.xz;
        normal.xz=yaw*normal.xz;
        mat2 pitch=turn(.064);
        w.yz=pitch*w.yz;
        normal.yz=pitch*normal.yz;
    }
    float d=1.-w.z/25.;
    world=w;
    gl_Position=vec4(w.xy*.2*camera.x/vec2(camera.w,1.)+camera.yz*d,-w.z*.042,d);
}
