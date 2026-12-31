#version 300 es
precision highp float;
uniform sampler2D view;
in vec2 st;
out vec4 frag;
float noise(vec2 p){
    return fract(52.982*fract(dot(p,vec2(.06711,.00583))));
}
void main(){
    vec2 source=st;
    vec3 scene=textureLod(view,source,0.).rgb;
    vec3 glow=textureLod(view,source,3.).rgb;
    vec3 ambient=textureLod(view,source,5.).rgb;
    scene+=max(vec3(0.),glow-.47)*.25+pow(ambient,vec3(2.2))*.103;
    vec2 lens=st-vec2(.5);
    scene*=max(.57,1.05-dot(lens,lens)*.87);
    scene=scene/(.943+.19*scene);
    scene=pow(max(scene,vec3(0.)),vec3(1.09,1.09,1.04));
    frag=vec4(scene+.007*(noise(gl_FragCoord.xy)-.5),1.);
}
