// Ce que la page Manette utilise de three.js ; esbuild en fait src/vendor/three.js (window.THREE).
// npm run vendor
export {
  WebGLRenderer, Scene, PerspectiveCamera, Group, Mesh, Object3D,
  MeshPhysicalMaterial, MeshStandardMaterial, MeshBasicMaterial,
  ExtrudeGeometry, Shape, Path, CylinderGeometry, CapsuleGeometry, BoxGeometry, PlaneGeometry, SphereGeometry,
  TorusGeometry, LatheGeometry, CircleGeometry, RingGeometry, BufferGeometry,
  Vector2, Vector3, Color, CanvasTexture, Euler, Quaternion, MathUtils, Box3,
  DirectionalLight, AmbientLight, HemisphereLight, PointLight, SpotLight,
  PMREMGenerator, Raycaster, ACESFilmicToneMapping, AgXToneMapping, SRGBColorSpace, DoubleSide, BackSide, FrontSide,
  AdditiveBlending, NormalBlending,
} from 'three';
