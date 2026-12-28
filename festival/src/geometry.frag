#version 300 es
precision highp float;
in vec3 color,normal,world;
in vec2 uv;
flat in int kind;
out vec4 outColor;
uniform vec4 clock;
float grain(vec2 p){return fract(52.982*fract(dot(p,vec2(.06711,.00583))));}
void main(){
    vec3 c=color;
    float phase=clock.x*(6.2831853/180.);
    vec3 view=normalize(vec3(0.,0.,25.)-world);
    vec3 n=normalize(normal);
    if(dot(view,n)<0.) n=-n;
    float rim=clamp(1.-dot(n,view),0.,1.);
    float sun=max(0.,dot(n,normalize(vec3(-.48,.64,.73))));
    float shade=.38+.68*sun;
    vec3 cool=vec3(.51,.82,1.1);
    vec3 warm=vec3(1.,.73,.38);
    vec3 spec=reflect(-view,n);
    float glint=pow(max(0.,dot(spec,normalize(vec3(-.32,.55,.86)))),34.);
    float glitter=grain(gl_FragCoord.xy);
    if(kind==7||kind==8){
        vec2 a=abs(uv-.5)*2.;
        float d=length(a);
        float fall=pow(max(0.,1.-d),3.);
        float flare=kind==8?pow(max(0.,1.-min(a.x,a.y)*20.),2.)*max(0.,1.-d):0.;
        c*=.42*fall+1.24*flare+.81*pow(fall,7.);
        outColor=vec4(c,1.);return;
    }
    if(kind==1||kind==3){
        float reflection=smoothstep(.81,.98,abs(sin(spec.y*5.2+spec.x*1.44)));
        float grid=pow(abs(cos(spec.x*13.)),25.);
        vec3 env=mix(cool*.16,warm*.85,max(reflection*.53,grid*reflection));
        c=c*(shade*.82+.12)+mix(c*env,env,kind==3?.49:.16)*.62+1.08*glint+rim*rim*warm*.23;
        if(kind==3) c+=pow(max(0.,spec.y-.1),6.)*.61*cool;
    }else if(kind==2){
        c*=1.02+clock.y*.15;
    }else if(kind==4){
        c*=.42+.46*sun+glitter*.11;
        c+=max(.0,n.y)*.05*cool;
    }else if(kind==5||kind==6||kind==10||kind==12){
        float rib=pow(abs(cos(uv.x*3.14159*16.)),42.);
        float thread=sin(uv.y*73.)*.024+sin(uv.x*103.)*.024;
        float light=.46+.29*(1.-rim)+.26*sun+thread;
        if(kind==6){
            light+=.16*uv.y;
            light-=.21*pow(abs(cos(uv.y*3.14)),4.);
            c*=.86+.13*cos(world.x*3.7+world.y*1.73);
            light-=.22*(1.-smoothstep(0.,.15,uv.y));
            c+=glitter*.043;
        }
        if(kind==5||kind==10){
            light-=.23*rib;
            light+=.089*sin(uv.y*42.);
            if(kind==10){
                vec2 paper=(uv-vec2(.25,.5))*vec2(12.,6.);
                float sunlit=.5+.5*cos(atan(paper.y,paper.x)*6.+phase*9.);
                light*=.58+.43*smoothstep(.18,.27,abs(length(paper)-.31*sunlit-.8));
            }
        }
        c*=light;
        c+=warm*(.035+.124*max(.0,1.-rim)+glint*.31);
        if(kind==12) c+=.19*cool*pow(abs(cos(uv.x*37.7)),17.);
        c+=warm*.106*rim;
    }else if(kind==9){
        c*=shade+.088*sin(world.y*46.+.091*sin(world.x*13.));
    }else if(kind==11){
        c*=.72+.49*sun+glitter*.09;
        c+=warm*.33*pow(rim,3.);
        if(min(uv.y,1.-uv.y)<.054)c+=warm*.11;
    }else{
        c*=shade;
        c+=cool*.055*rim;
    }
    if(clock.z<.5 && world.y< -4.12 && kind==0) {
        float radius=length(world.xz);
        float lights=exp(-2.*abs(radius-4.65));
        c*=.42+.34*smoothstep(1.,4.5,radius);
        c+=warm*.18*lights;
        c+=.06*pow(.5+.5*sin(world.x*7.),4.);
        c+=.02*glitter;
    }
    float mist=clamp((-world.z-3.5)*.039,0.,.7);
    c=mix(c,vec3(.11,.22,.32),mist*(kind==2?.39:1.));
    outColor=vec4(c,1.);
}
