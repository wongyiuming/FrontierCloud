#version 300 es
precision highp float;
uniform vec4 camera;
in vec2 st;
out vec4 frag;
void main(){
    vec2 uv=(st*2.-1.-camera.yz)*vec2(camera.w,1.)/camera.x;
    vec3 color=vec3(.018,.025,.062)+vec3(.008,.025,.04)*exp(-2.*abs(uv.y));
    color+=vec3(.004,.023,.067)*exp(-3.*length(uv-vec2(.84,.65)));
    vec2 lunar=uv-vec2(1.065,.659);
    color+=vec3(.059,.165,.27)*exp(-24.*length(lunar));
    float moon=1.-smoothstep(.026,.029,length(lunar));
    color+=vec3(.5,.79,1.)*moon*(.12+.83*smoothstep(.027,.034,length(lunar-vec2(.011,.007))));
    // The snowfield catches the lamps in a broad pool below the tree.
    vec2 ground=(uv+vec2(0.,.63))*vec2(1.,2.83);
    float d=length(ground);
    vec2 cell=ground*vec2(115.,92.);
    float glint=fract(52.982*fract(dot(floor(cell),vec2(.06711,.00583))));
    glint=pow(glint,12.)*(1.-smoothstep(.04,.55,length(fract(cell)-.5)));
    float bank=.5+.5*sin(52.*uv.y+sin(4.*uv.x))*.32+.11*sin(95.*uv.y+uv.x*2.);
    vec3 snow=vec3(.029,.089,.145)*(.73+bank*.59)*exp(-2.8*abs(uv.y+.51));
    snow+=vec3(.52,.31,.119)*exp(-6.8*d*d);
    snow+=vec3(.235,.113,.064)*exp(-2.2*d*d);
    snow+=vec3(.69,.48,.29)*glint*exp(-3.*d*d);
    snow+=vec3(.22,.12,.055)*exp(-240.*abs(d-.589));
    color=mix(color,snow,smoothstep(.35,.48,-uv.y));
    frag=vec4(color,1.);
}
