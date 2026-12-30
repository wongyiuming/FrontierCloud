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
    if(kind==16){
        float d=length(uv-.5)*2.;
        float body=1.-smoothstep(.12,.48,d);
        float haze=pow(max(0.,1.-d),2.);
        outColor=vec4(color*(.63*body+.25*haze),0.);return;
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
    if(kind==20){
        // Facets pick up a cool horizon and twin strips of reflected light.
        vec3 bary=vec3(1.-uv.x-.5*uv.y,uv.x-.5*uv.y,uv.y);
        vec3 edge=smoothstep(vec3(.0),max(vec3(.00001),fwidth(bary)*.85),bary);
        float bevel=1.-min(min(edge.x,edge.y),edge.z);
        float horizon=spec.y+.19*spec.x;
        float strip=exp(-32.*abs(horizon+.23))+.74*exp(-38.*abs(spec.x+.55));
        float mirror=smoothstep(.08,.54,horizon);
        vec3 violet=vec3(.56,.38,.98);
        vec3 env=mix(violet,vec3(.56,.97,1.),.5+.5*spec.x);
        c*=.21+.33*sun+.48*mirror;
        c+=env*(.09*sun+.41*strip+.25*rim*rim);
        c+=vec3(.73,.9,1.)*(bevel*(.12+.29*sun)+1.42*glint);
    }else if(kind==26){
        c*=.64+.40*sun+glitter*.05;
        c+=warm*.19*rim*rim;
    }else if(kind==27){
        c*=.57+.45*sun+glitter*.045;
        c+=warm*(.21*glint+.17*rim*rim);
    }else if(kind==1||kind==3){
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
    }else if(kind==5||kind==6||kind==10||kind==12){
        float rib=pow(abs(cos(uv.x*3.14159*16.)),42.);
        float thread=sin(uv.y*73.)*.024+sin(uv.x*103.)*.024;
        float light=.46+.29*(1.-rim)+.26*sun+thread;
        if(kind==6){
            float flutes=pow(abs(sin((uv.x-.5)*32.)),4.);
            float tip=smoothstep(.74,1.,uv.y);
            float gilding=pow(tip,3.);
            float caustic=.5+.5*cos(3.7*world.x+1.73*world.y-.16*sin(phase*11.));
            light*=.54+.54*smoothstep(.04,.81,uv.y)+.14*flutes+.102*caustic;
            light+=.083*glitter;
            c=mix(c,vec3(1.,.68,.21),.52*gilding);
            c+=warm*.26*caustic*tip+glint*.23;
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
        if(kind==12){
            float fold=cos(uv.x*75.398);
            float filament=sin(uv.x*452.39);
            c*=.89+.123*fold+.039*filament+.16*uv.y;
            c+=warm*(.19*pow(max(0.,fold),9.)+.12*smoothstep(.87,.99,uv.y));
        }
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
