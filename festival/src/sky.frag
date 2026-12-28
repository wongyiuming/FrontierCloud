#version 300 es
precision highp float;
uniform vec4 clock;
uniform vec4 camera;
in vec2 st;
out vec4 frag;
void main(){
    vec2 uv=(st*2.-1.-camera.yz)*vec2(camera.w,1.)/camera.x;
    float halo=exp(-.82*dot(uv,uv));
    vec3 color=mix(vec3(.009,.024,.073),vec3(.063,.215,.343),halo);
    color+=mix(vec3(.155,.184,.243),vec3(.176,.124,.147),clock.z)*exp(-abs(uv.y+.30)*2.1);
    if(clock.z>.5){
        float d=distance(uv,vec2(.56,.585));
        color+=vec3(.21,.21,.20)*exp(-6.*d);
        color+=vec3(.89,.79,.52)*(1.-smoothstep(.088,.091,d));
        color+=.053*clock.y*vec3(1.,.57,.31);
    } else {
        color+=vec3(.38,.24,.12)*exp(-2.64*length(uv-vec2(0.,.78)));
        color+=vec3(.055,.10,.163)*pow(abs(cos(uv.x*2.1)),12.);
    }
    frag=vec4(color,1.);
}
