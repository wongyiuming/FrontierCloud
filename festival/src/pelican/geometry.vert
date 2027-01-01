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
    float crank=-phase*120.+.44;
    float wheel=-phase*240.;
    int anim=int(motion);
    kind=int(surface);
    normal=n;
    vec3 w=p;
    color=tint;
    uv=st;
    if(kind==16)uv.x+=20.*(crank-.44)/TAU;
    if(anim==2||anim==3||anim==12||anim==13){
        // The saddle and both handlebars are independent weight-bearing points.
        float weight=anim==13?1.-smoothstep(-.85,1.,p.x):1.;
        vec2 seat=vec2(-.68,.04);
        float effort=sin(crank*2.+.62);
        mat2 lean=turn(weight*(-.037+.026*effort+.014*sin(phase*13.)));
        if(anim==2){
            float blink=seed*smoothstep(.987,.9999,cos(phase*46.+.83*sin(phase*21.)+2.1));
            w.y=mix(w.y,2.46,blink*.98);
            mat2 nod=turn(.034+.026*sin(2.*crank-1.5)+.043*sin(phase*15.)+.095*clock.y);
            vec2 neck=vec2(.04,1.72);
            w.xy=neck+vec2(.074,.249)+nod*(w.xy-neck);
            normal.xy=nod*normal.xy;
        }else if(anim==3){
            w.y+=.139*seed*sin(-crank*2.-seed*7.);
            w.z+=.141*seed*cos(phase*85.-seed*5.);
        }
        w.xy=seat+lean*(w.xy-seat);
        w.y+=weight*(.05+.021*effort)*smoothstep(.15,1.85,p.y);
        w.z+=weight*.065*sin(crank)*smoothstep(.2,1.7,p.y);
        normal.xy=lean*normal.xy;
    }else if(anim>=4 && anim<=6){
        vec2 hip=vec2(-.58,.24),knee=vec2(.12,-.55),ankle=vec2(-.34,-1.655);
        vec2 hub=vec2(-.23,-1.84),arm=turn(crank)*vec2(.53*sign(p.z),0.);
        mat2 flex=turn(-.095+.33*arm.y-.18*arm.x);
        vec2 foot=hub+arm+flex*(ankle-hub);
        // Solve to the rotated ankle. Both webbing and pedal pivot about the spindle.
        vec2 ray=foot-hip;
        vec2 joint=hip+.5*ray+normalize(vec2(-ray.y,ray.x))*sqrt(max(0.,1.26*1.26-.25*dot(ray,ray)));
        if(anim==4) bone(w.xy,hip,knee,hip,joint);
        else if(anim==5) bone(w.xy,knee,ankle,joint,foot);
        else {
            w.xy=hub+arm+flex*(p.xy-hub);
            normal.xy=flex*normal.xy;
        }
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
        w.x+=mod(seed-phase*300.+2.5*TAU,5.*TAU)-2.5*TAU-seed;
    }else if(anim==11){
        w.x+=.46*sin(phase*5.+seed);
        w.y+=.037*sin(phase*41.+seed);
    }
    if((anim>0 && anim<=8)||anim>=12){
        mat2 yaw=turn(.28+clock.w+.092*sin(phase*6.));
        if(anim==14)w=vec3(1.65*seed,-3.35,0.);
        w.xz=yaw*w.xz;
        normal.xz=yaw*normal.xz;
        mat2 pitch=turn(.108);
        w.yz=pitch*w.yz;
        normal.yz=pitch*normal.yz;
        if(anim==14){
            // Project each footprint from its wheel's actual point of contact.
            w.xy+=p.xy;
            w.z-=.16;
        }
    }
    float d=1.-w.z/25.;
    world=w;
    gl_Position=vec4(w.xy*.2*camera.x/vec2(camera.w,1.)+camera.yz*d,-w.z*.042,d);
}
