#version 300 es
precision highp float;
uniform sampler2D view;
in vec2 st;
out vec4 frag;
void main(){
    vec3 scene=textureLod(view,st,0.).rgb;
    vec3 glow=textureLod(view,st,3.).rgb;
    vec2 offset=st-.5;
    scene+=max(glow-.81,vec3(0.))*.125;
    scene*=1.015-.151*dot(offset,offset);
    frag=vec4(scene,1.);
}
