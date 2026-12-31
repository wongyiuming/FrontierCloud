#version 300 es
precision highp float;
uniform sampler2D view;
in vec2 st;
out vec4 frag;
void main(){
    vec3 scene=textureLod(view,st,0.).rgb;
    vec3 bloom=textureLod(view,st,3.).rgb;
    vec3 soft=textureLod(view,st,5.).rgb;
    scene+=max(bloom-.21,vec3(0.))*.13+max(soft-.28,vec3(0.))*.12;
    frag=vec4(scene,1.);
}
