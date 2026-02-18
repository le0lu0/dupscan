import { useState } from 'react';
import Folders from './Folders';
import Duplicates from './Duplicates';

export default function Dashboard({ user, onLogout }) {
  const [activeTab, setActiveTab] = useState('folders');

  const handleLogout = async () => {
    await fetch('/api/auth/logout', { method: 'POST' });
    onLogout();
    window.location.reload();
  };

  return (
    <div className="min-h-screen bg-gray-50">
      <nav className="bg-white shadow px-6 py-4 flex justify-between items-center sticky top-0 z-10">
        <h1 className="text-xl font-bold text-gray-800 flex items-center gap-2">
          🔍 DupScan
        </h1>
        <div className="flex items-center gap-4">
          <span className="text-gray-600">Hi, {user}</span>
          <button 
            onClick={handleLogout} 
            className="text-sm bg-red-50 text-red-600 px-3 py-1 rounded hover:bg-red-100 transition"
          >
            Logout
          </button>
        </div>
      </nav>
      
      <div className="max-w-7xl mx-auto mt-6 px-4 pb-12">
        <div className="flex border-b border-gray-200 mb-6">
          <button 
            className={`py-3 px-6 font-medium transition ${activeTab === 'folders' ? 'border-b-2 border-blue-500 text-blue-600' : 'text-gray-500 hover:text-gray-700'}`}
            onClick={() => setActiveTab('folders')}
          >
            📂 Folder Management
          </button>
          <button 
            className={`py-3 px-6 font-medium transition ${activeTab === 'scan' ? 'border-b-2 border-blue-500 text-blue-600' : 'text-gray-500 hover:text-gray-700'}`}
            onClick={() => setActiveTab('scan')}
          >
            🚀 Scan & Clean
          </button>
        </div>

        <div className="bg-white rounded-lg shadow p-6 min-h-[500px]">
          {activeTab === 'folders' && <Folders />}
          {activeTab === 'scan' && <Duplicates />}
        </div>
      </div>
    </div>
  );
}
