#version 300 es
precision highp float;
in vec3 color,normal,world;
in vec2 uv;
flat in int kind;
out vec4 outColor;
void main(){
    if(kind==2){outColor=vec4(color,1.);return;}
    if(kind==7){
        vec2 q=uv*2.-1.;
        float a=.74*max(0.,exp(-4.6*dot(q,q))-.011);
        outColor=vec4(a*color,a);
        return;
    }
    vec3 n=normalize(normal),eye=normalize(vec3(0.,0.,25.)-world);
    if(dot(n,eye)<0.)n=-n;
    vec3 sun=normalize(vec3(-.76,.9,.54));
    float lit=dot(n,sun);
    float rim=pow(1.-clamp(dot(n,eye),0.,1.),3.);
    vec3 reflectDir=reflect(-eye,n);
    float spec=pow(max(dot(reflectDir,sun),0.),37.);
    vec3 warm=vec3(1.,.85,.56);
    vec3 light=mix(vec3(.47,.59,.74),vec3(1.12,1.04,.96),smoothstep(-.48,.94,lit));
    light+=vec3(.16,.082,.026)*max(-n.y,0.);
    vec3 c=color*light;
    if(kind==16){
        float d=length(vec2(fract(uv.x)-.5,uv.y*.3));
        float aa=clamp(fwidth(d),.01,.2);
        float pin=1.-smoothstep(.16-aa,.16+aa,d);
        float plate=.5+.5*sin(3.14159265*uv.x);
        c=mix(c+vec3(.22,.15,.08)*plate,vec3(1.,.78,.36)*light,pin);
    }
    c+=warm*(.065*spec+rim*(.12+.31*max(0.,lit)));
    if(kind==1||kind==3){
        float band=reflectDir.y+.102*reflectDir.x;
        float shine=.72*exp(-32.*abs(band-.3))+.62*exp(-38.*abs(reflectDir.x+.68));
        c*=.54+.56*smoothstep(-.05,.21,band);
        c+=mix(color,warm,.47)*shine+vec3(.89,.98,1.)*(.23*rim+.71*spec);
    }else if(kind==5){
        c+=warm*(.10*spec+.06*rim);
    }else if(kind==9){
        c*=.97+.055*sin(world.y*52.+sin(world.x*7.));
    }
    outColor=vec4(c,1.);
}
