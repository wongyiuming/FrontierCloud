#version 300 es
precision highp float;
uniform vec4 camera;
uniform vec4 clock;
uniform sampler2D view;
in vec2 st;
out vec4 frag;
float noise(vec2 p){
    return fract(52.982*fract(dot(p,vec2(.06711,.00583))));
}
void main(){
    vec2 uv=(st*2.-1.-camera.yz)*vec2(camera.w,1.)/camera.x;
    float phase=clock.x*(6.2831853/180.);
    float edge=clock.z==1.?-.84:-10.;
    vec2 source=st;
    float y=max(0.,edge-uv.y);
    float wave=0.;
    if(y>0.){
        wave=sin(y*218.+phase*54.+uv.x*4.)+.52*sin(y*507.-phase*32.+uv.x*18.);
        float flatten=2.22;
        source.y+=(flatten+1.)*y*.5*camera.x;
        source.y+=wave*min(.012,y*.041);
        source.x+=wave*min(.015,y*.09);
    }
    vec3 scene=textureLod(view,source,0.).rgb;
    vec3 glow=textureLod(view,source,3.).rgb;
    vec3 ambient=textureLod(view,source,5.).rgb;
    scene+=max(vec3(0.),glow-.47)*.25+pow(ambient,vec3(2.2))*.103;
    if(y>0.){
        vec3 sea=vec3(.021,.008,.012);
        float mirror=.39;
        scene=mix(sea,scene,mirror*exp(-y*.87));
        scene+=vec3(.51,.22,.09)*smoothstep(1.,1.5,wave)*.08;
        scene+=.011*sin(y*386.);
    }
    vec2 lens=st-vec2(.5);
    scene*=max(.57,1.05-dot(lens,lens)*.87);
    if(clock.z==1. || clock.z==3.) scene+=clock.y*vec3(.093,.047,.026)*exp(-.39*length(uv-vec2(.65,.14)));
    scene=scene/(.943+.19*scene);
    scene=pow(max(scene,vec3(0.)),vec3(1.09,1.09,1.04));
    frag=vec4(scene+.007*(noise(gl_FragCoord.xy)-.5),1.);
}
