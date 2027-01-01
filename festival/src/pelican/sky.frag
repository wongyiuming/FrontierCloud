#version 300 es
precision highp float;
uniform vec4 camera;
in vec2 st;
out vec4 frag;
float hash(vec2 p){return fract(52.982*fract(dot(p,vec2(.06711,.00583))));}
float edge(float x){return 1.-smoothstep(-.009,.009,x);}
float cloud(vec2 q){
    q.x=mod(q.x+9.,18.)-9.;
    float d=length(q)-1.07;
    d=min(d,length(q-vec2(-1.16,-.28))-.81);
    d=min(d,length(q-vec2(1.08,-.22))-.72);
    d=min(d,length(q-vec2(1.93,-.36))-.54);
    d=min(d,length(q-vec2(-2.03,-.43))-.48);
    float base=-q.y-.43-.054*cos(2.4*q.x)-.035*sin(5.3*q.x);
    return (1.-smoothstep(-.052,.011,max(d,base)))*(.68+.32*smoothstep(-.51,.49,q.y));
}
float hill(float x){
    return .55*sin(1.19*x+.46*sin(2.14*x))+.19*cos(x*3.27)+.049*sin(7.31*x)+.013*sin(37.*x);
}
void main(){
    vec2 p=(st*2.-1.-camera.yz)*vec2(camera.w,1.)*5./camera.x;
    float x=p.x,y=p.y;
    vec3 c=mix(vec3(1.,.873,.702),vec3(.075,.534,.794),smoothstep(-1.53,5.76,y));
    c+=vec3(.0,.089,.098)*exp(-.36*(y-2.12)*(y-2.12));
    vec3 sun=vec3(1.,.934,.682);
    float d=length(p-vec2(-4.58,2.54));
    c+=vec3(.68,.26,.079)*exp(-d*.71);
    c=mix(c,vec3(1.,.975,.805),edge(d-.84));
    c+=.09*exp(-2.9*abs(d-.84));
    vec3 white=vec3(1.,.977,.898);
    c=mix(c,white,.55*cloud((p-vec2(3.96,3.56))*vec2(1.62,3.4)));
    c=mix(c,white,.74*cloud((p-vec2(-7.2,1.68))*vec2(.87,1.84)));
    c=mix(c,white,.81*cloud((p-vec2(6.57,1.14))*vec2(.73,1.19)));
    c=mix(c,white,.58*cloud((p-vec2(1.17,.29))*vec2(.99,2.8)));
    float crest=hill(x-.7)+.3*sin(x*1.86);
    c=mix(c,vec3(.68,.79,.83),edge(y+.47-.59*crest));
    c=mix(c,vec3(.412,.667,.727),edge(y+1.2-.79*hill(x+1.)));
    float cape=.39*hill(x*1.43)-1.36+1.31*exp(-.67*abs(x+6.11));
    c=mix(c,vec3(.235,.508,.591),edge(y-cape));
    c+=vec3(.205,.121,.064)*exp(-1.1*abs(x+4.6))*(1.-smoothstep(-.94,.32,y));
    // Ripples and a warm path of sunlight in the lee of the islands.
    if(y<-.97){
        float depth=-.97-y;
        c=mix(vec3(.259,.698,.797),vec3(.038,.425,.614),smoothstep(0.,1.82,depth));
        c+=vec3(.015,.059,.033)*sin(6.2*depth+.7*sin(1.54*x));
        float row=floor(55.*depth);
        vec2 cell=vec2(x*2.9/(1.+.009*row)+hash(vec2(row,7.)),depth*55.);
        float k=hash(floor(cell));
        float glimmer=exp(-1.27*abs(x+4.59));
        float wave=1.-smoothstep(.39,.48,length(fract(cell)-.5));
        c+=vec3(.57,.81,.88)*wave*pow(k,7.)*.215;
        c+=sun*(.18+wave*k*1.6)*glimmer;
        c+=.08*cos(depth*107.)*exp(-depth*6.);
    }
    if(y<-2.7){
        c=mix(vec3(.914,.704,.509),vec3(.998,.86,.634),smoothstep(-4.86,-2.75,y));
        if(y> -2.86)c=vec3(1.,.955,.771);
        if(y> -2.99 && y< -2.86)c=vec3(.743,.488,.373);
        if(abs(y+4.22)<.052)c=vec3(1.,.965,.824);
        float shadow=exp(-.34*x*x-26.*pow(abs(y+3.32+.059*x),2.));
        c=mix(c,vec3(.32,.217,.276),.38*shadow);
    }
    c+=.023*(hash(gl_FragCoord.xy)-.5);
    frag=vec4(c,1.);
}
