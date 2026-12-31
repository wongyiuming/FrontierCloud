#version 300 es
precision highp float;
in vec3 color,normal,world;
in vec2 uv;
flat in int kind;
out vec4 outColor;
uniform vec4 clock;
float grain(vec2 p){return fract(52.982*fract(dot(p,vec2(.06711,.00583))));}
void main(){
    if(kind==14){outColor=vec4(color,1.);return;}
    if(kind==15){
        float opacity=.77*(1.-smoothstep(.11,1.,length(uv-.5)*2.));
        outColor=vec4(color*opacity,opacity);return;
    }
    if(kind==13){
        float h=uv.y;
        float stripe=uv.x;
        float curtains=max(0.,h);
        float foot=exp(-74.*abs(h));
        float aurora=exp(-9.*curtains)*smoothstep(-.105,.005,h);
        float threads=pow(.51+.214*sin(stripe*62.)+.15*sin(stripe*139.)+.126*sin(stripe*239.),3.);
        vec3 tint=mix(color,vec3(.14,.18,.86),smoothstep(.0,.43,h));
        float intensity=.43*foot+.29*aurora+threads*(.44*foot+aurora*1.17);
        outColor=vec4(tint*intensity*.68,0.); return;
    }
    vec3 c=color;
    if(kind==7||kind==8){
        vec2 a=abs(uv-.5)*2.;
        float d=length(a);
        float fall=pow(max(0.,1.-d),3.);
        float flare=kind==8?pow(max(0.,1.-min(a.x,a.y)*20.),2.)*max(0.,1.-d):0.;
        c*=.42*fall+1.24*flare+.81*pow(fall,7.);
        outColor=vec4(c,0.);return;
    }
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
    if(kind==1||kind==3){
        // Softboxes, a dark equator and a narrow rim on polished metal or glass.
        float band=spec.y+.12*spec.x;
        float flash=smoothstep(.68,.92,band);
        float strip=exp(-38.*abs(band+.41));
        float edge=pow(max(0.,spec.x),8.);
        float sheen=pow(max(0.,dot(spec,normalize(vec3(-.56,.52,.63)))),7.);
        vec3 env=mix(warm,cool,step(.5,band));
        float a=kind==3?.29:.13;
        c*=.22+.57*sun+.27*smoothstep(-.05,.21,band)+.22*flash;
        c+=mix(c,env,a)*(.67*strip+sheen+.55*edge);
        c+=glint*1.28+flash*cool*a+rim*rim*warm*.28;
        if(kind==3) c+=.24*cool*edge+.12*glitter*flash;
    }else if(kind==2){
        c*=1.02+clock.y*.15;
    }else if(kind==4){
        c*=.56+.47*sun+glitter*.16;
        c+=max(.0,n.y)*.05*cool;
    }else if(kind==5){
        float rib=pow(abs(cos(uv.x*3.14159*16.)),42.);
        float thread=sin(uv.y*73.)*.024+sin(uv.x*103.)*.024;
        float light=.46+.29*(1.-rim)+.26*sun+thread;
        light-=.23*rib;
        light+=.089*sin(uv.y*42.);
        c*=light;
        c+=warm*(.035+.124*max(.0,1.-rim)+glint*.31);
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
    float mist=clamp((-world.z-3.5)*.039,0.,.7);
    c=mix(c,vec3(.11,.22,.32),mist*(kind==2?.39:1.));
    outColor=vec4(c,1.);
}
