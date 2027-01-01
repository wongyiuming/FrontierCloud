#version 300 es
precision highp float;
uniform sampler2D view;
in vec2 st;
out vec4 frag;
void main(){
    vec3 scene=textureLod(view,st,0.).rgb;
    vec3 glow=textureLod(view,st,3.).rgb;
    // Smooth high-contrast subpixel spokes without a second full-size render target.
    vec3 nearColor=textureLod(view,st,1.).rgb;
    vec3 delta=abs(scene-nearColor);
    float contrast=max(delta.r,max(delta.g,delta.b));
    scene=mix(scene,nearColor,.31*smoothstep(.064,.31,contrast));
    vec2 offset=st-.5;
    scene+=max(glow-.79,vec3(0.))*.135;
    scene*=1.015-.151*dot(offset,offset);
    frag=vec4(scene,1.);
}
